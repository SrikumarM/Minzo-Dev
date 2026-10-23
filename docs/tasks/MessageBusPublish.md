# MessageBusPublish@1

> Status: not in v1 (post-v1). A pipeline that uses this task fails to compile.
>
> Tier: Cloud. Provider-pluggable through a cloud connection kind; backlog.
>
> Provider-pluggable: the `cloud` connection's provider adapter decides which cloud service is called. Adapters are backlog.

## Purpose

Sends one message to a queue on a cloud message bus from a server job. It can sign the message
with a certificate, and it can hold the step open until the receiver reports that its work is
done.

## Platforms & demands

| Item | Value |
|---|---|
| Platforms | Runs in the server. No agent is used. |
| Automatic demands | None. |
| Pool | `pool: server` only. |

## Inputs

`—` in the Aliases column means no alias. `—` in the Default column means no default. `—` in
the Allowed values column means any value.

| Input | Aliases | Type | Default | Allowed values | Required | Description |
|---|---|---|---|---|---|---|
| `cloudConnection` | `connectedServiceName` | connection:cloud | — | A `cloud` connection | Yes | Connection whose identity may send to the queue. |
| `messageBusQueueName` | — | string | — | — | Yes | Queue that receives the message. |
| `messageBusNamespace` | — | string | — | — | Yes | Namespace of the message bus that holds the queue. |
| `messageBody` | — | multiLine | — | JSON | No | Content of the message. |
| `sessionId` | — | string | — | — | No | Session the message belongs to. A queue that uses sessions rejects a message without one. |
| `signPayload` | — | boolean | `false` | `true`, `false` | No | Sign the message with the certificate in `certificateString`. |
| `certificateString` | — | string | — | — | When `signPayload` = `true` | Secret variable that holds the certificate. |
| `signatureKey` | — | string | `signature` | — | No. Shown when `signPayload` = `true` | Name of the message property that carries the signature. Empty means `signature`. |
| `waitForCompletion` | — | boolean | `false` | `true`, `false` | No | Keep the step running until the receiver reports a task-completed event. |
| `useDataContractSerializer` | — | boolean | `true` | `true`, `false` | No | Encode the body with the .NET data contract serializer. Set `false` to send the body as a raw stream. |

## Outputs

None.

## Behaviour

1. The scheduler runs the task in the server when it reaches the `pool: server` job.
2. The provider adapter of `cloudConnection` gets access to `messageBusNamespace`.
3. The server builds the message from `messageBody`, encoded as `useDataContractSerializer`
   says. It sets `sessionId` when given.
4. With `signPayload: true`, the server signs the body with the certificate and stores the
   signature in the `signatureKey` message property.
5. The server adds the run's coordinates (plan, job and step ids) as message properties, so that
   the receiver can report back. Property names: TBD.
6. The server sends the message to `messageBusQueueName`.
7. With `waitForCompletion: false`, the task succeeds once the bus accepts the message.
8. With `waitForCompletion: true`, the server waits until the receiver posts a task-completed
   event to the server's task-completion endpoint. The event's result becomes the task result.
   The endpoint and its payload: TBD. The job's `timeoutInMinutes` limits the wait.

## Examples

Tell a downstream system that a release is ready:

```yaml
jobs:
  - job: Notify
    pool: server
    steps:
      - task: MessageBusPublish@1
        inputs:
          cloudConnection: prod-cloud
          messageBusNamespace: release-events
          messageBusQueueName: releases
          useDataContractSerializer: false
          messageBody: |
            { "app": "orders-api", "version": "$(Build.BuildNumber)" }
```

Send a signed message and wait for the receiver:

```yaml
jobs:
  - job: Provision
    pool: server
    timeoutInMinutes: 30
    steps:
      - task: MessageBusPublish@1
        inputs:
          cloudConnection: prod-cloud
          messageBusNamespace: provisioning
          messageBusQueueName: requests
          sessionId: $(Build.BuildId)
          messageBody: |
            { "environment": "staging" }
          signPayload: true
          certificateString: $(signingCertificate)
          waitForCompletion: true
```

## Migrating

See [task-map](../migration/task-map.md).
