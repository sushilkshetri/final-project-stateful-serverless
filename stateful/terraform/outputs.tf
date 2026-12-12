# The test scripts, collect_cloudwatch.py and scripts/deploy.sh read these.

output "http_url" {
  value = "http://${aws_lb.app.dns_name}"
}

output "region" {
  value = var.region
}

output "table" {
  value = aws_dynamodb_table.state.name
}

# Log group with the per-request log lines.
output "log_groups" {
  value = [aws_cloudwatch_log_group.app.name]
}

output "ecr_repository" {
  value = aws_ecr_repository.app.repository_url
}

output "ecs_cluster" {
  value = aws_ecs_cluster.app.name
}

output "ecs_service" {
  value = aws_ecs_service.app.name
}

output "alb_arn_suffix" {
  value = aws_lb.app.arn_suffix
}

output "max_batch" {
  value = var.max_batch
}

output "task_cpu" {
  value = var.task_cpu
}

output "task_memory_mb" {
  value = var.task_memory_mb
}
