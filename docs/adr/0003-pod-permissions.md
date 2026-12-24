# 0003 Assume the pod can be taken over

## Context

Strangers connect straight to this process. There is no proxy in front that understands SSH.

## Options

| Option | For | Against |
|---|---|---|
| Default pod settings | Nothing to configure | A bug gives a cluster token, a writable disk and the internal network |
| Everything the app does not need is removed | A takeover reaches only the chat database | Debugging needs an ephemeral container |
| Also a sandboxed runtime such as gVisor | Protects the node kernel | Extra runtime on a single small node, slower network |

## Decision

The second option, listed in [run.md](../run.md#pod). CI runs the image read-only, without
capabilities and as UID 65532, so a change that needs more fails before it is merged.

## Costs

- The process can still read its own host key and database password.
- The role can change its own tables because the app applies its migrations.

## Revisit when

- The node runs other workloads whose data must survive a kernel exploit.
