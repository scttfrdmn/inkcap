---
title: Deploy Runbook
---

# Deploy Runbook

Rolling a release out to production, one availability zone at a time.

> [!IMPORTANT]
> Deploys are frozen from Friday 16:00 to Monday 09:00 UTC. Outside that
> window, any engineer on the rota may deploy.

```dot title="Figure 1: a zone's path through a deploy"
digraph {
  rankdir=LR;
  node [shape=box, style=rounded];
  drain -> rollout -> health;
  health -> next [label="ok"];
  health -> rollback [label="fail"];
  rollback [color="#cf222e"];
}
```

## Steps

1. Tag the release and wait for CI to publish the image.
2. Run the script below with the tag. It drains each zone, rolls out, and
   waits for health checks before moving on.
3. Watch the dashboard for ten minutes after the last zone.

The loop over zones, taken straight from the script in the repository
(highlighted: the rollback path):

```sh include="scripts/deploy.sh" lines="8-18" title="scripts/deploy.sh" showLineNumbers {5-9}
```

> [!WARNING]
> `fleetctl drain` waits at most 120 seconds. Long-lived connections are cut
> after that; schedule deploys away from batch jobs.

## Rollback

| Symptom | Action | Owner |
|---|---|---|
| health check fails | automatic: the script rolls the zone back | script |
| error rate above 1% | `fleetctl rollback --zone <zone>` | on-call |
| data migration failed | stop; page the database team | DBA on-call |

> [!TIP]
> `fleetctl status --all` shows the image every zone is running.
