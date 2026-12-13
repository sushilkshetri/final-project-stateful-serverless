# Stateless side: one stateless web service (Go, on ECS Fargate) behind a
# load balancer, and the DynamoDB table every request reads and writes. It
# is built the same way as the stateful side, so the only difference between
# the two is where the state lives. There is no Lambda function or API
# Gateway, because Learner Lab shuts down accounts that put load on Lambda.
# Learner Lab can't create IAM roles, so everything runs as the existing
# LabRole. scripts/deploy.sh pushes the service's image before this runs.

terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 5.0, < 7.0"
    }
  }
}

provider "aws" {
  region = var.region
}

data "aws_iam_role" "lab" {
  name = "LabRole"
}

data "aws_vpc" "default" {
  default = true
}

data "aws_subnets" "default" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.default.id]
  }
}

locals {
  name = "${var.prefix}-stateless"
}

# One table for events and counters; partition key "pk" holds "<kind>#<id>".
resource "aws_dynamodb_table" "state" {
  name         = local.name
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "pk"

  attribute {
    name = "pk"
    type = "S"
  }
}

resource "aws_ecr_repository" "app" {
  name         = "${local.name}-api"
  force_delete = true
}

# ---------- load balancer in front of the service ----------

# Public, so the load tests can reach it. Torn down after every session.
resource "aws_security_group" "alb" {
  name   = "${local.name}-alb"
  vpc_id = data.aws_vpc.default.id

  ingress {
    from_port   = 80
    to_port     = 80
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# The service only takes traffic from the load balancer.
resource "aws_security_group" "app" {
  name   = "${local.name}-api"
  vpc_id = data.aws_vpc.default.id

  ingress {
    from_port       = 8080
    to_port         = 8080
    protocol        = "tcp"
    security_groups = [aws_security_group.alb.id]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_lb" "app" {
  name               = local.name
  load_balancer_type = "application"
  subnets            = data.aws_subnets.default.ids
  security_groups    = [aws_security_group.alb.id]
}

resource "aws_lb_target_group" "app" {
  name                 = local.name
  port                 = 8080
  protocol             = "HTTP"
  target_type          = "ip"
  vpc_id               = data.aws_vpc.default.id
  deregistration_delay = 5

  health_check {
    path                = "/healthz"
    interval            = 10
    healthy_threshold   = 2
    unhealthy_threshold = 3
  }
}

resource "aws_lb_listener" "http" {
  load_balancer_arn = aws_lb.app.arn
  port              = 80
  protocol          = "HTTP"

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.app.arn
  }
}

# ---------- the service on ECS Fargate ----------

resource "aws_ecs_cluster" "app" {
  name = local.name
}

resource "aws_cloudwatch_log_group" "app" {
  name              = "/ecs/${local.name}-api"
  retention_in_days = 7
}

resource "aws_ecs_task_definition" "app" {
  family                   = "${local.name}-api"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.task_cpu
  memory                   = var.task_memory_mb
  execution_role_arn       = data.aws_iam_role.lab.arn
  task_role_arn            = data.aws_iam_role.lab.arn

  # Graviton, the same as the stateful side.
  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "ARM64"
  }

  container_definitions = jsonencode([{
    name         = "api"
    image        = "${aws_ecr_repository.app.repository_url}:${var.image_tag}"
    essential    = true
    portMappings = [{ containerPort = 8080, protocol = "tcp" }]
    environment = [
      { name = "TABLE", value = aws_dynamodb_table.state.name },
      { name = "PORT", value = "8080" },
    ]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        "awslogs-group"         = aws_cloudwatch_log_group.app.name
        "awslogs-region"        = var.region
        "awslogs-stream-prefix" = "api"
        # Never let a slow log pipe hold up a request.
        "mode"            = "non-blocking"
        "max-buffer-size" = "25m"
      }
    }
  }])
}

resource "aws_ecs_service" "app" {
  name            = "${local.name}-api"
  cluster         = aws_ecs_cluster.app.id
  task_definition = aws_ecs_task_definition.app.arn
  desired_count   = 1 # the same compute as the stateful side's one owner node
  launch_type     = "FARGATE"

  # Replace the task the same way as the stateful side, so a test never
  # reaches an old copy.
  deployment_minimum_healthy_percent = 0
  deployment_maximum_percent         = 100
  wait_for_steady_state              = true

  network_configuration {
    subnets          = data.aws_subnets.default.ids
    security_groups  = [aws_security_group.app.id]
    assign_public_ip = true # reaches ECR and DynamoDB without a NAT gateway
  }

  load_balancer {
    target_group_arn = aws_lb_target_group.app.arn
    container_name   = "api"
    container_port   = 8080
  }

  timeouts {
    create = "10m"
    update = "10m"
  }

  depends_on = [aws_lb_listener.http]
}

# ---------- dashboard ----------

# Per-minute numbers to watch during a run. collect_cloudwatch.py saves the
# same numbers for each run.
resource "aws_cloudwatch_dashboard" "main" {
  dashboard_name = local.name
  dashboard_body = jsonencode({
    widgets = [
      {
        type = "metric", x = 0, y = 0, width = 12, height = 6
        properties = {
          title  = "Load balancer: requests and 5xx answers"
          region = var.region, stat = "Sum", period = 60
          metrics = [
            ["AWS/ApplicationELB", "RequestCount", "LoadBalancer", aws_lb.app.arn_suffix],
            [".", "HTTPCode_Target_5XX_Count", ".", "."],
          ]
        }
      },
      {
        type = "metric", x = 12, y = 0, width = 12, height = 6
        properties = {
          title  = "Load balancer: time to answer (seconds)"
          region = var.region, period = 60
          metrics = [
            ["AWS/ApplicationELB", "TargetResponseTime", "LoadBalancer", aws_lb.app.arn_suffix, { stat = "p50" }],
            ["...", { stat = "p99" }],
          ]
        }
      },
      {
        type = "metric", x = 0, y = 6, width = 12, height = 6
        properties = {
          title  = "Service: CPU and memory (%)"
          region = var.region, period = 60
          metrics = [
            ["AWS/ECS", "CPUUtilization", "ClusterName", aws_ecs_cluster.app.name, "ServiceName", aws_ecs_service.app.name, { stat = "Maximum" }],
            [".", "MemoryUtilization", ".", ".", ".", ".", { stat = "Maximum" }],
          ]
        }
      },
      {
        type = "metric", x = 12, y = 6, width = 12, height = 6
        properties = {
          title  = "DynamoDB: units used, failed conditional writes, throttles"
          region = var.region, stat = "Sum", period = 60
          metrics = [
            ["AWS/DynamoDB", "ConsumedWriteCapacityUnits", "TableName", aws_dynamodb_table.state.name],
            [".", "ConsumedReadCapacityUnits", ".", "."],
            [".", "ConditionalCheckFailedRequests", ".", "."],
            [".", "WriteThrottleEvents", ".", "."],
          ]
        }
      },
      # From the per-request log lines (Logs Insights, run when the dashboard
      # is opened): what lost races cost the service.
      {
        type = "log", x = 0, y = 12, width = 12, height = 6
        properties = {
          title  = "Service: retries and failed conditional writes"
          region = var.region, view = "timeSeries", stacked = false
          query  = "SOURCE '${aws_cloudwatch_log_group.app.name}' | filter ispresent(retries) | stats sum(retries) as retries, sum(condition_failed) as condition_failed by bin(1m)"
        }
      },
      {
        type = "log", x = 12, y = 12, width = 12, height = 6
        properties = {
          title  = "Service: time inside the service (ms)"
          region = var.region, view = "timeSeries", stacked = false
          query  = "SOURCE '${aws_cloudwatch_log_group.app.name}' | filter ispresent(latency_ms) | stats pct(latency_ms, 50) as p50, pct(latency_ms, 99) as p99 by bin(1m)"
        }
      },
    ]
  })
}
