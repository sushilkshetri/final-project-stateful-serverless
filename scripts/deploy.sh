#!/usr/bin/env bash
# Builds one side's Docker image and deploys the side to AWS with Terraform.
# Run it from the repo root. The image registry (ECR) is created without
# asking, because the image has to be pushed before the rest can start; for
# everything else Terraform shows its plan and asks first.
#
#   ./scripts/deploy.sh stateless
#   ./scripts/deploy.sh stateful
#   MAX_BATCH=1 ./scripts/deploy.sh stateful   # owner node saves after every request (test 1)
#
# Needs: Terraform, the AWS CLI with your Learner Lab credentials, Docker,
# and AWS_REGION in .env.
set -euo pipefail

side=${1:-}
case "$side" in stateless | stateful) ;; *) echo "usage: deploy.sh <stateless|stateful>" >&2; exit 1 ;; esac

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
if [ -f .env ]; then
	set -a
	. ./.env
	set +a
fi
region=${AWS_REGION:?set AWS_REGION in .env}

# tf runs Terraform in the side's folder.
tf() {
	terraform -chdir="$side/terraform" "$@"
}

tf init -input=false >/dev/null

# A new tag every time, so ECS always runs the image built just now.
tag=$(date +%Y%m%d%H%M%S)
vars=(-var "region=$region" -var "image_tag=$tag")
if [ "$side" = stateful ]; then vars+=(-var "max_batch=${MAX_BATCH:-100}"); fi

# The image registry must exist before the image can be pushed to it.
tf apply "${vars[@]}" -target=aws_ecr_repository.app -auto-approve
repo=$(tf output -raw ecr_repository)
aws ecr get-login-password --region "$region" | docker login --username AWS --password-stdin "${repo%%/*}"
docker build --platform linux/arm64 -f "$side/Dockerfile" -t "$repo:$tag" .
docker push "$repo:$tag"

tf apply "${vars[@]}"

# The test scripts and collect_cloudwatch.py read the side's URLs and names from here.
mkdir -p experiments/results/raw
tf output -json >"experiments/results/raw/resources-$side.json"

# Terraform waited until the new task was running. The load balancer sends
# it requests once two health checks pass, about 20 seconds later.
health="$(tf output -raw http_url)/healthz"
for i in $(seq 1 36); do
	if curl -sf --max-time 10 -o /dev/null "$health"; then break; fi
	if [ "$i" -eq 36 ]; then
		echo "The $side side is not answering at $health; see its log group in CloudWatch:" >&2
		tf output -json log_groups >&2
		exit 1
	fi
	sleep 5
done
echo "The $side side is up at $(tf output -raw http_url)"
