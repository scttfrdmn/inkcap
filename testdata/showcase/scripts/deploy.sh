#!/bin/sh
# deploy.sh: roll a new build out to the fleet, one zone at a time.
set -eu

VERSION=${1:?usage: deploy.sh VERSION}
ZONES="us-east-1a us-east-1b us-east-1c"

for zone in $ZONES; do
	echo "deploying $VERSION to $zone"
	fleetctl drain --zone "$zone" --timeout 120s
	fleetctl rollout --zone "$zone" --image "app:$VERSION"
	fleetctl health --zone "$zone" --wait 300s || {
		echo "health check failed in $zone; rolling back" >&2
		fleetctl rollback --zone "$zone"
		exit 1
	}
done
echo "done: $VERSION is live in every zone"
