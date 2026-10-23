# LoadBalancerMembership@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.

> Tier: Dep. Deprecated at the source; spec only, not planned.

> Kept for completeness. No replacement task; use `CloudCli@1` with the provider's CLI.

## Purpose

Takes the machine the job runs on out of a cloud load balancer's back-end pool, or puts it
back. A deployment job disconnects the machine, deploys, then connects it again, so the
machine gets no traffic while it is being updated.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Linux and Windows |
| Automatic demands | None. |
| Pool | Deployment jobs on an environment's `virtualMachine` resources. The task acts on the machine that runs it. Not available in `pool: server`. |

## Inputs

`—` in the Default column means no default. `—` in the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `ConnectedServiceName` | connection:cloud | — | Name of a `cloud` connection | Yes | Connection used to call the cloud provider. |
| `ResourceGroupName` | — | string | — | — | Yes | Resource group that holds the load balancer. |
| `LoadBalancer` | — | string | — | — | Yes | Name of the load balancer. |
| `Action` | — | pickList | — | `Disconnect`, `Connect` | Yes | `Disconnect` removes this machine's primary network interface from the back-end pool, so it stops receiving traffic. `Connect` adds it back, so the balancing rules send it traffic again. |

## Outputs

None.

## Behaviour

1. Ask the provider adapter to find the cloud virtual machine that matches the agent's machine,
   and its primary network interface. How the match is made, for example by host name or
   instance metadata: TBD.
2. Find `LoadBalancer` in `ResourceGroupName`.
3. `Disconnect`: remove the interface from the load balancer's back-end pools. `Connect`: add
   it to them. Which pools when the load balancer has several: TBD.
4. Wait until the provider reports the change as complete. Time limit: TBD.
5. The task fails when the machine, the interface or the load balancer cannot be found, or
   when the provider rejects the change.

## Examples

```yaml
jobs:
  - deployment: Web
    environment:
      name: production
      resourceType: virtualMachine
    strategy:
      rolling:
        maxParallel: 1
        deploy:
          steps:
            - task: LoadBalancerMembership@1
              displayName: Drain this machine
              inputs:
                cloudConnection: prod-cloud
                ResourceGroupName: web-prod
                LoadBalancer: web-prod-lb
                Action: Disconnect
            - script: ./deploy.sh
            - task: LoadBalancerMembership@1
              displayName: Put this machine back
              inputs:
                cloudConnection: prod-cloud
                ResourceGroupName: web-prod
                LoadBalancer: web-prod-lb
                Action: Connect
```

## Migrating

See [task-map](../migration/task-map.md).
