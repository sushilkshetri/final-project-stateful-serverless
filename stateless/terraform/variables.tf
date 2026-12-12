variable "region" {
  description = "AWS region; scripts/deploy.sh passes AWS_REGION from .env"
  type        = string
  default     = "us-west-2"
}

variable "prefix" {
  description = "Start of every resource name"
  type        = string
  default     = "sds"
}

variable "image_tag" {
  description = "Tag of the service image in ECR; scripts/deploy.sh sets it"
  type        = string
}

variable "task_cpu" {
  description = "CPU units of the service (1024 = 1 vCPU); keep it the same on both sides"
  type        = number
  default     = 1024
}

variable "task_memory_mb" {
  description = "Memory of the service; keep it the same on both sides"
  type        = number
  default     = 2048
}
