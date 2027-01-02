# doko

Helm chart for [doko](https://github.com/kmetaxas/doko), an AI-assisted
document management system: it monitors locations for incoming scans, runs
tesseract OCR, classifies and reconstructs documents with Ollama, and files
them into a configurable folder structure. The chart deploys the doko server
(REST API + Web UI) as a single container.

## Prerequisites

- A doko container image, built with ``make docker-build`` from the repo
  (ships tesseract + poppler baked in). The chart defaults to
  `doko:<appVersion>`; set `image.repository`/`image.tag` to your registry
  path.
- PostgreSQL, e.g. a CloudNative-PG cluster. CNPG creates a
  `<cluster-name>-app` secret with ready-to-use connection details; the chart
  consumes it directly (see below).
- An Ollama endpoint. doko talks to Ollama Cloud for classification and
  optionally a local Ollama for embeddings; nothing Ollama-related is deployed
  by this chart.

## TL;DR

```console
# Ollama Cloud API key (env var in the pod; never written to the config file)
kubectl create secret generic doko-ollama --from-literal=OLLAMA_API_KEY='<key>'

helm install doko ./helm/doko \
  --set cnpg.secretName=doko-pg-app \
  --set ollama.apiKeySecret.name=doko-ollama \
  --set image.repository=ghcr.io/you/doko
```

## Database (CNPG)

With `cnpg.enabled=true` (default), the chart builds the doko `database.url`
at startup from the standard CNPG connection secret:

- `cnpg.secretName` — the `<cluster-name>-app` secret created by CNPG
  (required; the chart fails fast when empty).
- `cnpg.uriKey` — key holding the full URI (`uri` in standard CNPG secrets).
- `cnpg.sslmode` — optional `sslmode` query parameter appended to the URI.
  Empty keeps pgx's `prefer` default, which works with CNPG's TLS listener.

A `render-config` init container copies the ConfigMap-rendered `doko.yaml` and
substitutes the URI from the secret, so the password never lands in a
ConfigMap. Set `cnpg.enabled=false` to use a static `database.url` instead.

## Storage

Volumes are deliberately not assumed. Declare them under `persistence`, one
entry per volume:

```yaml
persistence:
  scans:                       # SMB/Hetzner storage box the scanner writes to
    existingClaim: doko-scans-smb
    mountPath: /mnt/scans
  data:                        # or omit existingClaim to create a PVC
    size: 10Gi
    storageClass: hetzner-smb
    mountPath: /var/lib/doko
```

- `existingClaim` binds an existing PVC (e.g. created by the SMB CSI driver);
  without it the chart creates a `<release>-<name>` PVC with `size`/`storageClass`.
- For raw volume definitions (CSI SMB `secretRef`, hostPath, NFS, ...) use
  `extraVolumes`/`extraVolumeMounts`.

Paths in `config` (e.g. `config.storage.root`, `config.sources[].localfs.path`,
`config.filing.localfs.root`) must match the configured `mountPath`s.

> **CIFS caveat:** doko's category-first view supports three modes
> (`config.filing.category_view.mode`): `symlink` (default when unset and a
> template is configured), `copy`, and `disabled`. Plain CIFS/SMB mounts do
> not support symlinks — use `copy` there (at the cost of duplicated
> storage). The view is rebuildable at any time with
> `doko views rebuild [--prune] [--dry-run]`; inside Kubernetes, run it
> against the deployed pod (it reuses the rendered config):
>
> ```console
> kubectl -n <namespace> exec deploy/<release>-doko -- \
>   doko views rebuild --config /etc/doko/doko.yaml --dry-run
> ```
>
> Remember to mount the category view root (a `persistence` entry or an
> `extraVolume`) when you enable the view.

## OCR (tesseract)

doko execs `tesseract`, `pdftoppm` and `pdftotext` (Poppler) as subprocesses,
so they must exist on PATH inside the doko container. **They are baked into
the image at build time** — the repo's `Dockerfile` installs
`tesseract-ocr`, `poppler-utils`, and the language packs (`eng`, `deu`,
`fra`, `ell`) — and nothing is installed at runtime. Keep
`config.ocr.languages` in sync with the tessdata actually shipped in the
image; extra languages require a rebuild with the matching
`tesseract-ocr-<lang>` package.

`pdftotext` powers the `prefer_embedded` text-layer policy and tesseract's
PDF output (needed for `ocr.searchable_pdf`); both ship with the packages
above.

**Requirement:** because the binaries are dynamically linked, the doko image
must be glibc-based (the Dockerfile builds `FROM debian:12-slim`). A
`scratch` image cannot exec them.

## OpenCloud

The chart deploys nothing for OpenCloud — it is an external system Doko
reaches over HTTPS. Configure the connection under `config.connections`
(URL, auth secret refs, optional CA bundle), the source under
`config.sources` with `type: opencloud`, and optionally the filing
destination `config.filing.type: opencloud`. See `docs/opencloud.rst` for
the full configuration reference and the wire behavior the integration
relies on.

## Browser authentication

To restrict the web UI to an identity-provider group, set `config.auth`:
`oidc` (issuer, client id, redirect URL) plus `allowed_groups`. The client
secret, when required, is read by the pod from a file path or environment
variable — mount it from a secret, never write it into the chart's `config`.
With Kanidm, note that the `groups` token claim carries group **UUIDs**, so
`allowed_groups` must list UUIDs.

## Ingress

Standard Ingress; configure for your traefik + cert-manager setup:

```yaml
ingress:
  enabled: true
  className: traefik
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt-prod
  hosts:
    - host: doko.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: doko-example-com-tls
      hosts:
        - doko.example.com
```

## Values

See [values.yaml](values.yaml) for the complete annotated reference. Key
groups:

| Key | Purpose |
| --- | --- |
| `cnpg.*` | PostgreSQL via the CNPG `-app` secret |
| `database.*` | Static DB settings (`url` used only without CNPG) |
| `ollama.apiKeySecret` | Existing secret holding `OLLAMA_API_KEY` |
| `persistence.*` | Flexible volume declarations (existing claim or PVC) |
| `config.*` | Rendered into `doko.yaml` (mirrors the doko config schema) |
| `ingress.*` | Standard Ingress (traefik + cert-manager ready) |

## CI / lint

`ci/` holds values profiles used for chart verification:

```console
for f in ci/*.yaml; do helm lint -f "$f" . && helm template test -f "$f" . >/dev/null; done
```
