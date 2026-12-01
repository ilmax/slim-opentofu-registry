# slim-opentofu-registry

A lightweight, self-hosted **OpenTofu/Terraform provider registry** that also
renders **browsable, versioned docs** for every provider it serves.

One container (nginx + a small Go `refresh` binary), no database. Providers can
come from different hosts: each one is a block in a YAML file pointing at a
releases API (GitHub, or any host with a GitHub-style releases API). The
`refresh` loop caches release assets and docs onto local disk, and nginx serves
them as static files.

- Registry protocol for `tofu init` / `terraform init` (`/.well-known/terraform.json`, `/v1/providers/...`)
- Optional [provider network mirror protocol](https://opentofu.org/docs/internals/provider-network-mirror-protocol/)
- Per-release docs rendered with [Docsify](https://docsify.js.org/), with a version dropdown and sidebar search

## Configuration

The provider list is a YAML file, read from `/etc/slim-opentofu-registry/providers.yaml`
(override with `PROVIDERS_CONFIG`). With the Helm chart it comes from the `providers:` value.

```yaml
site:
  title: Provider Registry
providers:
  # A plain goreleaser release published on GitHub: no auth needed.
  # Platforms and hashes come from SHA256SUMS, the signing key from this file,
  # and the docs from docs/ in the tag archive.
  - slug: technitium
    title: Technitium
    docs:
      api: https://api.github.com
      owner: darkhonor
      repo: terraform-provider-technitium
      source: github
    registry:
      namespace: darkhonor
      type: technitium
      protocols: ["5.0"]            # default ["6.0"]
      signing_key:
        key_id: EB2B26D6C6F81F7D
        ascii_armor: "-----BEGIN PGP PUBLIC KEY BLOCK-----..."

  # A provider whose releases carry the registry metadata and docs assets
  # (see "Release layout" below), on a host that needs authentication.
  - slug: example
    title: Example
    docs:
      api: https://git.example.com/api/v1
      owner: acme
      repo: terraform-provider-example
      auth: spiffe
    registry:
      namespace: acme
      type: example
```

### Release layout

Two layouts are understood:

1. **Plain goreleaser output** (`docs.source: github`): `SHA256SUMS` lists the zips
   and their hashes, the signing key comes from `registry.signing_key`, and docs are
   taken from `docs/` in the tag's source archive.
2. **Registry metadata + docs assets** (default): each release carries
   `terraform-provider-<type>_<version>_registry.json` (`os`, `arch`, `filename`,
   `shasum`, `key_id`, `ascii_armor`), the provider zip, `SHA256SUMS`,
   `SHA256SUMS.sig`, and `terraform-provider-<type>_<version>_docs.zip`.

Docs are expected in the `terraform-plugin-docs` layout (`index.md`, `resources/`,
`data-sources/`, `guides/`).

### Authentication

`docs.auth` accepts `""` (anonymous) or `spiffe`. With `spiffe` the refresh loop
fetches a SPIFFE JWT-SVID for the audience in `JWT_AUDIENCE` and sends it as a
bearer token, which avoids long-lived shared secrets: the receiving host is
configured to trust the SPIFFE issuer and to pin the workload identity, e.g.
`spiffe://example.org/ns/registry/sa/slim-opentofu-registry`. The SPIFFE Workload
API socket is read from `SPIFFE_ENDPOINT_SOCKET`
(default `unix:///spiffe-workload-api/spire-agent.sock`).

Adding another mechanism means extending `Provider.jwtFor` and the `auth` validation in
`cmd/refresh/config.go`; the HTTP helpers only attach a bearer token.

## URLs

| Path | Content |
|------|---------|
| `/<slug>/` | Docs of the latest release |
| `/<slug>/versions` | Version list (docs + platforms) |
| `/<slug>/<ver>/` | Docs for a specific release |
| `/v1/providers/<ns>/<type>/versions` | Registry protocol: versions |
| `/v1/providers/<ns>/<type>/<ver>/download/<os>/<arch>` | Registry protocol: download info |
| `/version.json` | Image / chart version and build date (also shown in the footer) |

## Manual refresh

The cache is refreshed on start and then hourly (`REFRESH_SECONDS`, default `3600`).
On-demand refresh is anonymous, so do not expose this route publicly:

```bash
curl -X POST https://registry.example.com/api/refresh
```

It returns `202 {"ok":true}` when a refresh starts and `409` if one is already running.

## Hosting every release from a minimum version

By default `refresh` caches every release the API lists. Set `min_version` on a
provider to cache **every** release at or above it (all API pages are followed)
and ignore older ones:

```yaml
- slug: example
  min_version: "0.2.4"   # plain numeric X.Y.Z; compared numerically (0.10.0 > 0.9.0)
```

Pre-release tags (`0.5.0-rc1`) are never published, with or without `min_version`.
The content directory is not persistent, so a restarted pod rebuilds everything
from the releases; the start-up refresh retries (10s/30s/60s) if it fails.

Each release may carry one `terraform-provider-<type>_<ver>_registry.json` or one
`..._<ver>_<os>_<arch>_registry.json` per platform; all are merged. A release with
binaries but neither metadata nor a configured `signing_key` is logged and skipped.

## Network mirror

Add `mirror_hosts` under `registry` to also serve the provider network mirror
protocol (`/mirror/<host>/<namespace>/<type>/{index.json,<version>.json}`, with `zh:`
hashes computed from the cached zips). Users keep `source = "darkhonor/technitium"`
and point their CLI at the registry. List both default hosts, since Terraform uses
`registry.terraform.io` and OpenTofu `registry.opentofu.org`:

```yaml
registry:
  mirror_hosts: [registry.terraform.io, registry.opentofu.org]
```

```hcl
# ~/.terraformrc / ~/.tofurc
provider_installation {
  network_mirror {
    url     = "https://registry.example.com/mirror/"
    include = ["registry.terraform.io/darkhonor/*", "registry.opentofu.org/darkhonor/*"]
  }
  direct {
    exclude = ["registry.terraform.io/darkhonor/*", "registry.opentofu.org/darkhonor/*"]
  }
}
```

Scope the mirror with `include`/`exclude`: a bare `network_mirror` would route every
provider (aws, random, ...) through it.

The mirror carries no signatures: the CLI verifies the zip hash only, and `refresh`
does not check the GPG signature on `SHA256SUMS`, so trust rests on TLS to the source
host. Mirror installs only record hashes for the platform you ran on; run
`tofu providers lock -net-mirror=<url> -platform=linux_amd64 -platform=darwin_arm64`
(or the `terraform` equivalent) to lock the platforms you use.

## Deploying

Images and the Helm chart are published to ghcr.io on every `v*` tag:

| Artifact | Location |
|----------|----------|
| Container (amd64, arm64) | `ghcr.io/ilmax/slim-opentofu-registry` |
| Helm chart | `oci://ghcr.io/ilmax/charts/slim-opentofu-registry` |

```bash
helm install registry oci://ghcr.io/ilmax/charts/slim-opentofu-registry \
  --version <version> --namespace registry --create-namespace \
  --values my-values.yaml
```

`my-values.yaml` must set `providers:` (same shape as above under `providers`). The
chart does not expose the service by default; enable `httpRoute`/`listenerSet` (Gateway
API) or bring your own Ingress. Without a persistent volume the cache lives on the
container's disk and is rebuilt by a blocking refresh at start-up before nginx accepts
traffic.

## Layout

- `cmd/refresh/` — the `refresh` binary (cache loop, `serve` mode with `POST /refresh`)
- `site/` — Docsify shell and registry discovery document (`docsify-config.js` and the
  homepage `README.md` are regenerated by `refresh` from the providers YAML)
- `nginx.conf.template`, `docker-entrypoint.sh`, `Dockerfile` — the container
- `charts/slim-opentofu-registry/` — Helm chart

## Local build

```bash
make ci   # go test + build, helm lint/template, docker build
```

Runtime needs the SPIFFE Workload API only for providers with `auth: spiffe`.

## Releasing

Push a tag (`git tag v1.2.3 && git push origin v1.2.3`): the `Release` workflow builds
and pushes the image and packages and pushes the chart with the tag as chart version and
app version.

## License

[MIT](LICENSE)
