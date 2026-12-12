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
  description = "Tag of the owner node image in ECR; scripts/deploy.sh sets it"
  type        = string
}

variable "task_cpu" {
  description = "CPU units of the owner node (1024 = 1 vCPU); keep it the same on both sides"
  type        = number
  default     = 1024
}

variable "task_memory_mb" {
  description = "Memory of the owner node; each awake object takes about 10 KB, so 100,000 objects need about 1 GB"
  type        = number
  default     = 2048
}

variable "max_batch" {
  description = "Most requests per save; 1 is the save-every-request mode of test 1"
  type        = number
  default     = 100
}
