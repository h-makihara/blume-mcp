# blume-mcp

Blume MCP Platform - GitOps-driven deployment of Blume MCP instances.

## Prerequisites

- **Ingress Controller**: e.g., `ingress-nginx` (namespace: `ingress-nginx`).
- **DNS**: `external-dns` or wildcard DNS for Ingress hosts.
- **TLS Issuer**: cert-manager ClusterIssuer (default: `letsencrypt-prod`).

## Usage

### Sync and Render

```bash
make render ENV=int TAG=<image-tag>
```

### Deploy

```bash
make deploy ENV=int TAG=<image-tag>
```
