# blume-mcp

Blume MCP Platform - GitOps-driven deployment of Blume MCP instances.

## Prerequisites

- **Ingress Controller**: e.g., `ingress-nginx` (namespace: `ingress-nginx`).
- **DNS**: `external-dns` or wildcard DNS for Ingress hosts.
- **TLS Issuer**: cert-manager ClusterIssuer (default: `letsencrypt-prod`).

## Usage

### Local Rendering (Non-Destructive)

Render values for a specific environment without modifying files:

```bash
make render-local ENV=int
```

To update generated files before rendering:

```bash
make sync ENV=int TAG=<image-tag>
make render ENV=int
```

### Deploy (CI-Only)

Deployment is restricted to CI environments to prevent accidental local cluster changes.
It must be triggered with `CI=1`.

```bash
CI=1 make deploy ENV=int TAG=<image-tag>
```
