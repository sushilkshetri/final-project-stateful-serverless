#!/usr/bin/env bash
# Removes everything both sides created on AWS. Run it after every session,
# after collect_cloudwatch.py. Terraform lists what it will destroy and asks
# before doing it.
#
#   ./scripts/teardown.sh
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
if [ -f .env ]; then
	set -a
	. ./.env
	set +a
fi
region=${AWS_REGION:?set AWS_REGION in .env}

for side in stateful stateless; do
	if [ -f "$side/terraform/terraform.tfstate" ]; then
		echo "== $side"
		# image_tag only matters when deploying, but destroy needs a value.
		terraform -chdir="$side/terraform" destroy -var "region=$region" -var "image_tag=none"
	fi
done
