# Leash

**kagent and agent-sandbox run your agents. Leash keeps them on a leash.**

Leash is a Kubernetes operator that puts guardrails around AI agent workloads. You
write one `AgentPolicy` per agent: which destinations it may reach, plus a kill
switch. Leash turns it into network policy on whatever your cluster runs.

```yaml
apiVersion: leash.simplyzee.dev/v1alpha1
kind: AgentPolicy
metadata:
  name: claude-agent
  namespace: agents
spec:
  agentSelector:
    matchLabels:
      app: claude-agent
  egress:
    fqdns:
    - matchName: api.anthropic.com      # model provider
    endpoints:
    - namespace: mcp                    # in-cluster MCP servers
      selector:
        matchLabels:
          app: github-mcp
      ports: [8080]
  frozen: false                         # kill switch
```

Anything not on the list is denied. Flip `frozen: true` and every byte of egress
stops, DNS included.

Leash works with any agent runtime that runs as pods (kagent, agent-sandbox
`Sandbox`es, your own Deployments), because it selects agents by label.

## Network backends

Leash picks a backend at startup. `--network-backend=auto` (the default) uses
Cilium when the `CiliumNetworkPolicy` API exists and falls back to standard
Kubernetes `NetworkPolicy` otherwise. You can also force `cilium` or `kubernetes`.

| Capability                         | `cilium`                               | `kubernetes` (fallback)                         |
|------------------------------------|----------------------------------------|-------------------------------------------------|
| In-cluster endpoints               | ✅                                      | ✅                                               |
| CIDRs                              | ✅                                      | ✅                                               |
| FQDNs (`api.anthropic.com`)        | ✅ `toFQDNs`                            | ❌ blocked, reported as `Degraded`               |
| DNS filtered to allowed names only | ✅ DNS proxy refuses everything else    | ❌ DNS only opened when in-cluster endpoints need it |
| Kill switch                        | ✅ `egressDeny`, beats any other policy | ⚠️ removes all allow rules; other NetworkPolicies selecting the agents can still allow traffic |
| Requirements                       | Cilium ≥ 1.15                           | Any CNI that enforces NetworkPolicy (Calico, Antrea, AWS VPC CNI network policy agent, etc.) |

The fallback is always **fail closed**. If the backend can't express a rule, the
traffic that rule would allow stays blocked, and the policy reports
`Degraded=True` with the reason. On the fallback backend, use `egress.cidrs` to pin
external destinations.

```console
$ kubectl get agp -n agents
NAME           PHASE      BACKEND      FROZEN   DEGRADED   AGE
claude-agent   Enforced   kubernetes   false    True       2m
```

The backend is chosen once, at startup. If you install Cilium later, restart Leash.

## Getting started

Requirements: Go 1.24+, kubectl, a cluster (kind works; install Cilium for the full feature set).

```sh
make bootstrap     # first run: go mod tidy, generate deepcopy, CRDs and RBAC. Commit the result.
make test
make install       # CRDs
make run           # run the controller locally against your kubeconfig
```

Deploy in-cluster:

```sh
make docker-build docker-push IMG=ghcr.io/simplyzee/leash:dev
make deploy IMG=ghcr.io/simplyzee/leash:dev
```

## Demo

```sh
kubectl apply -f examples/demo/agent.yaml

# Allowed: the model API answers (404 for GET / is fine, it's reachable)
kubectl -n agents exec deploy/claude-agent -- curl -s -o /dev/null -w '%{http_code}\n' https://api.anthropic.com

# Blocked: anything else, including the DNS lookup (Cilium backend)
kubectl -n agents exec deploy/claude-agent -- curl -sS --max-time 5 https://example.com

# Watch the drops live (Cilium)
hubble observe --namespace agents --verdict DROPPED

# Kill switch
kubectl -n agents patch agp claude-agent --type merge -p '{"spec":{"frozen":true}}'
kubectl -n agents get events --field-selector reason=Frozen
```

## Gotchas

- **Search-path expansion.** With the default `ndots:5`, a pod resolving
  `api.anthropic.com` first tries `api.anthropic.com.<ns>.svc.cluster.local`.
  Cilium's DNS proxy refuses those lookups. Set `dnsConfig.options: [{name: ndots, value: "1"}]`
  on agent pods (as the demo does), or use fully qualified names with a trailing dot.
- **Policies add up.** Network policies are additive, so another policy that selects
  the same agent pods can widen what Leash allows. Only the Cilium kill switch
  (`egressDeny`) overrides other policies.
- **Empty selectors are rejected,** so a typo can't leash a whole namespace.

## API

| Kind            | Status    | What it does |
|-----------------|-----------|--------------|
| `AgentPolicy`   | v1alpha1  | Egress allowlist and kill switch |
| `AgentIdentity` | preview   | ServiceAccount and Vault short-lived credential binding. The API is stored; the controller lands in M2 |

## Roadmap

- [x] **M1:** `AgentPolicy` egress allowlist and kill switch (Cilium, with NetworkPolicy fallback)
- [ ] **M2:** `AgentIdentity`, per-run Vault dynamic credentials revoked when the run ends or the agent is frozen
- [ ] **M3:** LLM/MCP proxy sidecar: token budgets, model allowlist, MCP tool gating, approval via Slack
- [ ] **M4:** `AgentRun` audit trail to Loki and a Grafana dashboard
- [ ] Freeze also scales agents to zero and revokes leases; `kubectl leash freeze` plugin
- [ ] Admission check that warns when other policies widen an agent's egress
