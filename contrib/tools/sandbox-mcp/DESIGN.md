# Sandbox MCP Server — Design

## Overview

`sandbox-mcp-server` is an MCP tool server that wraps the
[agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox) Kubernetes SDK. It lets any
kagent agent create and use isolated code execution environments (sandboxes) via standard MCP tool
calls — no Kubernetes knowledge required, no opaque resource IDs exposed.

---

## Problem

Agents often need to run untrusted or exploratory code (data processing scripts, test harnesses,
build steps) in an environment that is:

- **Isolated** from the host and from other agents
- **Stateful within a conversation** (files written in step 1 are readable in step 2)
- **Platform-governed** (resource limits, network policy, allowed images set by ops)
- **Cleaned up automatically** when the session ends

None of the existing kagent MCP tools satisfy all four requirements simultaneously.

---

## Architecture

```
kagent Agent
    │  tool call: sandbox_run(template="python3", command="python script.py")
    │  MCP Streamable HTTP
    ▼
sandbox-mcp-server (this service)
    │  shares session context across calls
    │  auto-provisions SandboxClaim on first use
    ▼
Kubernetes API
    │  SandboxClaim → SandboxTemplate → Sandbox Pod
    ▼
agent-sandbox-controller
    │  reconciles SandboxClaim to Sandbox
    ▼
Sandbox Pod  (isolated container, ready for commands)
```

### Component Roles

| Component | Responsibility |
|---|---|
| `SessionStore` | Maps `(MCP session ID, template name)` → live `sandbox.Handle` |
| `Server` | Registers MCP tools; wraps `StreamableHTTPHandler`; intercepts DELETE for cleanup |
| Tool handlers | Validate inputs; call `SessionStore.GetOrCreate`; delegate to SDK |
| K8sHelper | Shared Kubernetes clients (sandbox SDK type); used for template listing |

---

## Session Model

MCP Streamable HTTP has built-in session tracking:

- On `initialize`, the server assigns a `Mcp-Session-Id` (random UUID) and returns it in the
  response header.
- All subsequent tool calls from that agent session include `Mcp-Session-Id`.
- On session termination (agent sends `DELETE /mcp` or disconnects), the server cleans up.

The `SessionStore` maintains:

```
sessions: map[sessionID] → sessionEntry
    sessionEntry: map[templateName] → sandbox.Handle
```

**One sandbox per (session × template).** If an agent calls `sandbox_run` with template `python3`
twice in the same session, both calls share the same sandbox pod — files persist between calls.
If the agent uses template `nodejs` in the same session, that is a separate, independent sandbox.

### Sandbox Lifecycle

```
GetOrCreate(sessionID, template)
    │
    ├─ handle exists && IsReady() → return it  (fast path)
    │
    ├─ handle exists && !IsReady() → evict + close (best-effort) → fall through
    │
    └─ no handle → sandbox.New(opts) + Open(ctx)
           → stores SandboxClaim, waits for pod ready, establishes tunnel
           → cache handle in sessionEntry
```

Cleanup triggers:

1. **MCP session DELETE** — `ServeHTTP` intercepts `DELETE /mcp`, calls `DeleteSession`
   asynchronously.
2. **Session TTL** — `SessionStore.RunGC` ticks on `SESSION_GC_INTERVAL`; evicts sessions idle
   for longer than `SESSION_TTL`.
3. **Server shutdown** — `main.go` defer calls `store.Shutdown` which closes all remaining
   sandboxes.

---

## Template Access Control

**Agents never supply image names, resource limits, or network policies.** They only supply a
`template` name (a Kubernetes DNS subdomain string). The platform team controls which
`SandboxTemplate` CRDs exist in the namespace; if a template does not exist, the tool returns
an error immediately, before any K8s resources are created.

Validation flow:

1. Tool handler calls `s.k8s.ExtensionsClient.SandboxTemplates(namespace).Get(ctx, name, ...)`
2. If the template does not exist (`IsNotFound`), the tool returns an MCP error with a helpful
   message including a pointer to `sandbox_list_templates`.
3. If the template exists, `GetOrCreate` is called.

This means the only way for an agent to create a sandbox is to reference a template that a
platform operator has explicitly provisioned.

---

## Tools

| Tool | Session Required | Description |
|---|---|---|
| `sandbox_list_templates` | No | List available `SandboxTemplate` names |
| `sandbox_run` | Yes | Execute a shell command; returns stdout/stderr/exit_code |
| `sandbox_write_file` | Yes | Write a UTF-8 file into the sandbox filesystem |
| `sandbox_read_file` | Yes | Read a file from the sandbox filesystem |
| `sandbox_list_files` | Yes | List a directory in the sandbox filesystem |
| `sandbox_file_exists` | Yes | Check whether a path exists |

**No `sandbox_destroy` tool.** Sandbox lifecycle is managed by the server, not the agent.
This prevents agents from accidentally destroying shared state mid-conversation.

---

## Configuration

All configuration comes from environment variables (see `values.yaml` for Helm defaults):

| Variable | Default | Description |
|---|---|---|
| `SANDBOX_NAMESPACE` | `kagent` | Kubernetes namespace for sandboxes and templates |
| `SERVER_ADDR` | `:8080` | HTTP listen address |
| `MCP_PATH` | `/mcp` | URL path for the MCP handler |
| `SESSION_TTL` | `60m` | Idle session TTL |
| `SESSION_GC_INTERVAL` | `5m` | GC run interval |
| `SANDBOX_READY_TIMEOUT` | `3m` | Timeout waiting for sandbox pod ready |
| `GATEWAY_NAME` | `""` | If set, use Kubernetes Gateway for sandbox routing |
| `GATEWAY_NAMESPACE` | `""` | Namespace of the Gateway resource |

---

## RBAC

The server pod's ServiceAccount needs a namespace-scoped Role in `SANDBOX_NAMESPACE`:

- `extensions.x-k8s.io/sandboxtemplates`: get, list, watch
- `extensions.x-k8s.io/sandboxclaims`: get, list, watch, create, delete
- `agents.x-k8s.io/sandboxes`: get, list, watch (readiness tracking)
- `core/pods`, `core/services`, `core/pods/portforward`: get, list, watch, create (port-forward tunnel)
- `discovery.k8s.io/endpointslices`: get, list, watch

---

## Relationship to `SandboxAgent` CRD

PR #1640 added a `SandboxAgent` CRD that runs the **agent runtime itself** inside a sandbox pod.
This MCP server is complementary: it gives agents **tools** to spin up additional sandboxes on
demand for code execution. The two can be used together — a `SandboxAgent` that also has the
`sandbox-mcp` tool can run in isolation _and_ execute code in further isolated environments.

---

## Deployment

The Helm chart in `./helm/` deploys:

1. A `Deployment` running `sandbox-mcp-server`
2. A `Service` exposing port 8080
3. A `ServiceAccount` + `Role` + `RoleBinding`
4. A `RemoteMCPServer` resource pointing kagent agents at the server

```bash
# Prerequisites: agent-sandbox CRDs installed
kubectl apply -f https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v0.3.10/manifest.yaml
kubectl apply -f https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v0.3.10/extensions.yaml

# Deploy the MCP server
helm install sandbox-mcp ./helm/ -n kagent

# Reference in an agent (example)
# See helm/templates/remotemcpserver.yaml for the RemoteMCPServer resource
```
