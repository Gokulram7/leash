# Leash Helm chart

Guardrails for AI agents on Kubernetes. See the
[project README](https://github.com/simplyzee/leash#readme) for what Leash does.

## Install

```sh
helm install leash oci://ghcr.io/simplyzee/charts/leash \
  --namespace leash-system --create-namespace
```

CRDs are in `crds/`: Helm installs them on first install but never upgrades or
deletes them. On upgrade, apply them yourself:

```sh
kubectl apply --server-side -f https://raw.githubusercontent.com/simplyzee/leash/v<version>/charts/leash/crds/
```

## Common settings

```yaml
controller:
  networkBackend: auto        # auto | cilium | kubernetes

vault:                        # AgentIdentity; Vault setup is in docs/vault.md
  enabled: true
  address: https://vault.vault.svc:8200
  role: leash
  extraEnv:
  - name: VAULT_CACERT
    value: /vault-ca/ca.crt
  extraVolumes:
  - name: vault-ca
    configMap: {name: vault-ca}
  extraVolumeMounts:
  - name: vault-ca
    mountPath: /vault-ca

gateway:                      # docs/gateway.md
  enabled: true
  config:
    providers:
      anthropic:
        url: https://api.anthropic.com
        auth:
          header: x-api-key
          valueFromEnv: ANTHROPIC_API_KEY
    mcpServers:
      github:
        url: http://github-mcp.mcp.svc:8080/mcp
  credentials:
    existingSecret: leash-gateway-credentials   # ANTHROPIC_API_KEY, SLACK_WEBHOOK_URL, ...
```

All options and their defaults are in [values.yaml](values.yaml).

With release name `leash`, the gateway is
`http://leash-gateway.<namespace>.svc.cluster.local:8080`. Leash automatically
allows egress to it for every AgentPolicy that sets `models` or `mcp`.

The `crds/` and `files/controller-role.yaml` files are generated: run
`make chart-sync` after changing the API or RBAC markers. CI fails if they
are out of date.
