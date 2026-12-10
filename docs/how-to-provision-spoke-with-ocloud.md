# How to provision a spoke with O-Cloud Manager

This guide builds a ZTP **hub** with `succulent-cli`, stops before the ZTP spoke is
deployed, and then provisions the **spoke** the O-Cloud Manager way with
[`ocloud`](https://github.com/sebrandon1/ocloud-cli), through a ProvisioningRequest.

Use it when the spoke must be visible to O2IMS and its BareMetalHost must stay
attached to Ironic for hardware sensors. A GitOps ZTP spoke does neither.

The two tools split the work:

| Step | Tool |
|---|---|
| Hub VM, ACM, GitOps, TALM, O-Cloud Manager | `succulent-cli` |
| Server onboarding, ClusterTemplate, ProvisioningRequest | `ocloud` |

## What you need

- `succulent-cli` (v0.2.0 or newer) and `ocloud` on `PATH`.
- A bare-metal host that is **not** held by another BareMetalHost, with its BMC
  reachable and its boot NIC known.
- Free DNS names for the spoke (`api`, `api-int`, console).
- The hub kubeconfig. `succulent-cli ztp kubeconfig` writes one.

Name the environment and cluster choices once and reuse them:

```sh
ENV=myenv                 # succulent environment
CLUSTER=my-cluster        # spoke cluster name
DOMAIN=example.com
```

## 1. Build the hub and stop before the spoke

`--stop-before-deployment` runs everything up to the point where the ZTP playbook
would deploy the spoke: the virtual SNO hub, the Gitea repository and the GitOps
setup. Nothing is deployed from that repository.

```sh
succulent-cli ztp provision \
  --env "$ENV" \
  --owner myuser --email myuser@example.com \
  --sno-full-tag 5.0.4 \
  --spoke-full-tag 5.0.4 \
  --type sno \
  --stop-before-deployment \
  --confirm
```

- `--sno-full-tag` pins an exact build. `--sno-tag` plus `--sno-release` selects a
  nightly or CI build instead; the default release type is `nightly`.
- The spoke tag is not used when the run stops before deployment. Pass the same
  value to keep the request consistent, or the version you will use in step 6.
- Run the same command with `--dry-run` first to see the posted form.

Follow the run:

```sh
succulent-cli get log --env "$ENV"
```

Wait for `PLAY RECAP` with `failed=0`. The hub install alone takes 30–45 minutes.

> **Release choice.** 4.22 and 5.0 both work as the hub release. The playbook
> installs LVMS from the `redhat-operator-index` catalog for that release; if the
> catalog carries no `lvms-operator`, the run stops at
> `lvms_operator_install : Fail if no recommended version found`. Check the log
> for that task before assuming the hub is fine. A pre-GA `rc` build is not a
> safe choice for a hub you intend to keep.

> **O-Cloud Manager is not part of the playbook.** `ztp provision` leaves the hub
> with ACM, GitOps and TALM, but no `oran-o2ims` operator. Install it before
> continuing (step 2).

## 2. Get the hub kubeconfig and confirm O-Cloud Manager

After a fresh provision, discard any cached kubeconfig: it points at a deleted
cluster.

```sh
succulent-cli ztp kubeconfig --env "$ENV" --choice management --dest ./hub.kubeconfig
export KUBECONFIG="$PWD/hub.kubeconfig"

ocloud hub info
```

Expect an O-Cloud Manager CSV `Succeeded` and an Inventory row `READY yes`.

The ZTP playbook does not install O-Cloud Manager. If `hub info` shows none, install the operator first:

```sh
ocloud hub install --wait
```

That creates the `oran-o2ims` namespace, an OperatorGroup and the `o-cloud-manager` Subscription, then waits for the CSV to reach `Succeeded` and the Inventory to report ready. A rerun reports the objects `unchanged`; `--dry-run` shows what would change.

`ocloud hub info` also prints the profile `ocloud` will use (for example `4.22`).
The profile decides the ClusterInstance shape, so check it before writing a
template.

## 3. Make the spoke image set available

The ClusterTemplate release must match a `ClusterImageSet` on the hub.

```sh
ocloud hub images --version 4.22
```

If the version you want is not listed, add it:

```yaml
apiVersion: hive.openshift.io/v1
kind: ClusterImageSet
metadata:
  name: img4.22.25-x86-64-appsub
spec:
  releaseImage: quay.io/openshift-release-dev/ocp-release@sha256:...
```

```sh
oc apply -f clusterimageset.yaml
```

Pin the release image by digest. `ocloud hub doctor` names image sets that have
been pruned.

## 4. Free the host from an existing ZTP spoke

Skip this step for a host that has never been provisioned. A BareMetalHost that
already points at the BMC blocks onboarding, so tear the old spoke down first.

```sh
ocloud ztp backup "$CLUSTER" --out ./backup
ocloud ztp teardown "$CLUSTER" --dry-run
ocloud ztp teardown "$CLUSTER" --confirm --wait
ocloud ztp power-off "$CLUSTER" --backup ./backup --confirm
```

- `backup` saves the ClusterInstance, its pull and BMC Secrets, the BareMetalHosts
  and the ManagedCluster. The files hold credentials: keep them out of git.
- `power-off` is required. Deleting a ClusterInstance leaves the nodes running, and
  they keep answering for the old API and ingress VIPs. A new cluster reusing those
  names then fails ManagedCluster import with an API certificate error.

## 5. Onboard the host

```sh
ocloud server import --from-backup ./backup --pool my-pool
ocloud server inspect-wait my-server --namespace my-pool
```

To onboard a host that was never in a ClusterInstance, describe it in `lab.yaml`
and use `ocloud server add -f lab.yaml`. `server add` and `server import` report
`created`/`updated`/`unchanged` for the pool namespace, the BMC Secret, the
network-data Secret and the BareMetalHost.

The `OCloudSite` and `ResourcePool` CRDs require a description in every release.
`ocloud` fills in a default when the lab file gives none.

The BareMetalHost is created `online: false`, because O-Cloud Manager drives
power during provisioning. Inspection is different: the host must be powered on
to boot the inspection image, and `ocloud` has no power command. Turn it on once:

```sh
oc patch bmh my-server -n my-pool --type merge -p '{"spec":{"online":true}}'
```

The network-data Secret must carry the address document under the key
`networkData`, which is the key Metal3 reads when it builds the inspection image.
Without it the image has no addresses and a host on a static-only network never
calls back, leaving the host in `inspecting` indefinitely. Current `ocloud`
writes `networkData` (and `nmstate` for consumers that use that name).

`inspect-wait` follows `registering → inspecting → available` and prints the
HardwareData. Only an `available` host is allocated.

## 6. Describe and validate the template

```sh
ocloud template init -f values.yaml
# add nodeNetworkConfig to values.yaml: addresses, DNS and routes
ocloud template check -f values.yaml --node-ip 192.0.2.10 --from-dns
ocloud template scaffold -f values.yaml --from-dns --node-ip 192.0.2.10 --apply
ocloud template validate my-namespace/my-template --wait
```

- `template init` reads the release, image sets and server types from the hub and
  asks for the rest. It writes `values.yaml` and stops.
- **Give the template its own namespace.** O-Cloud Manager creates a namespace
  named after the cluster when it provisions, and rejects the request when that
  namespace already exists. Use `--namespace my-cluster-tpl`, never the cluster
  name itself.
- `template check` catches the failures that would otherwise appear after the
  objects exist: missing image set, release mismatch, node IP outside the machine
  network, broken DNS.
- `scaffold` creates the template namespace, pull secret, the
  `ztp-<template-namespace>` policy namespace, both defaults ConfigMaps and the
  ClusterTemplate.
- On 4.22 the ClusterInstance defaults use a top-level `nodes` list; on 5.0 and 5.1
  they use `nodeGroups`. `--ocm-version` overrides the layout.
- **5.0 needs a `nodeNetwork.config`.** The ClusterInstance CRD rejects a `null` config, and O-Cloud Manager 5.0 renders one when the template supplies only `nodeNetwork.interfaces`. Put the address, DNS and routes under `nodeNetworkConfig` in `values.yaml`; `scaffold` renders it as `nodeNetwork.config`. Without it the request stays `progressing` while the controller logs `spec.nodes[0].nodeNetwork.config ... must be of type object: "null"`.
- `--from-dns` (with `--node-ip`) keeps every address the cluster's DNS names resolve to that is not the node itself, and renders them as day-0 extra IPs. Use it when the lab DNS records point at the old multi-node API and ingress VIPs.

Defaults referenced by a validated template become immutable. To change one, bump
the ConfigMap name and the template version.

## 7. Provision the spoke

```sh
ocloud provision create -f provision-values.yaml --dry-run
ocloud provision create -f provision-values.yaml
ocloud provision status <uuid> --watch
```

`create` checks `templateParameters` against the template schema and reuses the
UUID from `.ocloud/state.yaml`, so a re-run does not create a second request.

The request walks:

```
Validated → ClusterInstanceRendered → ClusterResourcesCreated
→ NodeAllocationRequestRendered → HardwareProvisioned
→ HardwareNodeConfigApplied → ClusterProvisioned → ConfigurationApplied → fulfilled
```

`status --watch` prints a line whenever progress changes and exits 0 once the
request is `fulfilled`. A failed request retries by itself once the cause is
fixed; `--watch` gives up only after it has stayed failed for the grace period.

## 8. Verify

```sh
ocloud verify cluster "$CLUSTER" --node-ip 192.0.2.10
ocloud spoke kubeconfig "$CLUSTER" --out ./spoke.kubeconfig --server-ip 192.0.2.10
oc --kubeconfig ./spoke.kubeconfig get co
oc --kubeconfig ./spoke.kubeconfig get clusterversion version
```

Expect `OK` for the `templateId` label on the ManagedCluster, the attached hosts,
the API certificate and the console; every cluster operator healthy; and the
ClusterVersion at the release you put in the template.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| Hub run fails at `lvms_operator_install : Fail if no recommended version found` | The catalog for that hub release has no `lvms-operator`. Pick a release whose catalog carries it; 4.22 and 5.0 did in testing. |
| Host stays in `inspecting` for more than about 15 minutes | The inspection image had no network data, so the ramdisk never called back. Check that the network-data Secret has a `networkData` key, then recreate the BareMetalHost. |
| `hub info` shows no profile, or `template scaffold` refuses the release | `ocloud` has no layout for that O-Cloud Manager release. Check `ocloud hub info` and the supported profiles. |
| `provision create` says the template is not validated | Run `ocloud template validate … --wait` and fix every failing check. |
| `ProvisioningRequestValidated` fails with `clusterName ownership check failed: namespace "X" already exists` | The ClusterTemplate lives in a namespace named after the cluster. Move it to its own namespace (a different `--namespace`), delete the old template, and recreate the request. |
| Request stays `progressing`; controller logs `nodeNetwork.config ... must be of type object: "null"` | 5.0 renders `config: null` when the template has only interfaces. Add `nodeNetwork.config` to the defaults ConfigMap in a new template version. |
| Provisioning stalls at `ClusterProvisioned` | `ocloud provision status` prints the ManagedCluster condition and the next step. A dial timeout usually means the old cluster still holds the VIPs: power off its hosts. |
| `server add` refuses the BMC | Another BareMetalHost owns that BMC. Tear down the old spoke first (step 4). |
| Console or API answers with the wrong certificate | An old cluster is still running on that address. Power it off and re-check with `ocloud verify cluster`. |
| A BIOS or firmware change hangs after the network-data Secret was rewritten | Rewriting network data on a provisioned host can stall servicing. Re-apply the same data unchanged; `ocloud` leaves formatting-only differences alone. |

## Where to read next

- `ocloud` command reference: `ocloud --help`, and the repository's
  `docs/commands.md` and `docs/walkthrough-sno.md`.
- O-Cloud Manager user guide for the release you run: `server-onboarding`,
  `template-overview` and `cluster-provisioning`.
