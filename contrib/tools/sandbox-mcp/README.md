# sandbox-mcp

MCP tool server that wraps the [agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox)
Kubernetes SDK. Gives kagent agents isolated, stateful code execution environments via standard
MCP tool calls — no Kubernetes knowledge required.

See [DESIGN.md](./DESIGN.md) for architecture details.

## Prerequisites

Install the agent-sandbox CRDs:

```bash
export VERSION="v0.3.10"
kubectl apply -f https://github.com/kubernetes-sigs/agent-sandbox/releases/download/${VERSION}/manifest.yaml
kubectl apply -f https://github.com/kubernetes-sigs/agent-sandbox/releases/download/${VERSION}/extensions.yaml
```

Create at least one `SandboxTemplate` in your namespace (platform operator task):

```yaml
apiVersion: extensions.x-k8s.io/v1alpha1
kind: SandboxTemplate
metadata:
  name: python3
  namespace: kagent
spec:
  podTemplate:
    spec:
      containers:
        - name: sandbox
          image: python:3.12-slim
          command: ["/bin/sh", "-c", "sleep infinity"]
          resources:
            limits:
              cpu: "1"
              memory: 512Mi
```

## Install

```bash
helm install sandbox-mcp ./helm/ -n kagent
```

## Configuration

| Variable | Default | Description |
|---|---|---|
| `SANDBOX_NAMESPACE` | `kagent` | Namespace for sandboxes and templates |
| `SERVER_ADDR` | `:8080` | HTTP listen address |
| `MCP_PATH` | `/mcp` | URL path for MCP handler |
| `SESSION_TTL` | `60m` | Idle session TTL |
| `SESSION_GC_INTERVAL` | `5m` | GC run interval |
| `SANDBOX_READY_TIMEOUT` | `3m` | Timeout waiting for sandbox pod ready |
| `GATEWAY_NAME` | `""` | Kubernetes Gateway name (production routing) |
| `GATEWAY_NAMESPACE` | `""` | Namespace of the Gateway |
| `LOG_LEVEL` | `info` | `info` or `debug` |

## Available Tools

| Tool | Description |
|---|---|
| `sandbox_list_templates` | List available SandboxTemplate names |
| `sandbox_run` | Execute a shell command; returns stdout/stderr/exit_code |
| `sandbox_write_file` | Write a UTF-8 file into the sandbox |
| `sandbox_read_file` | Read a file from the sandbox |
| `sandbox_list_files` | List a directory in the sandbox |
| `sandbox_file_exists` | Check whether a path exists |

## Agent Reference Example

```yaml
tools:
  - type: McpServer
    mcpServer:
      name: sandbox-mcp
      kind: RemoteMCPServer
      apiGroup: kagent.dev
      toolNames:
        - sandbox_list_templates
        - sandbox_run
        - sandbox_write_file
        - sandbox_read_file
        - sandbox_list_files
        - sandbox_file_exists
```

## Build

```bash
cd contrib/tools/sandbox-mcp
go mod tidy
docker build -t <registry>/sandbox-mcp-server:latest .
```
