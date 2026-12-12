# go-tools

Go command-line tools for CI, merge guards and infrastructure automation, released as checksum-pinned static binaries.

No tool here needs Node.js, Python or any runtime: each is one static Go binary (`CGO_ENABLED=0`) for `linux/amd64` and `linux/arm64`.

## Layout

| Path | Content |
| --- | --- |
| `cmd/<tool>/` | One `main` package per tool; the directory name is the binary name |
| `internal/` | Packages shared by the tools; not importable from other modules |
| `tools/<name>/` | One Go module per CI tool (`golangci-lint`, `goreleaser`, `svu`), pinned in its `go.mod` and verified by its `go.sum` |
| `scripts/install-tools.sh` | Builds the pinned CI tools from `tools/` |
| `.goreleaser.yaml` | Release builds and the `SHA256SUMS` file |
| `.golangci.yaml` | Linter configuration |
| `.pre-commit-hooks.yaml` | The hooks other repositories use through `repo: https://github.com/nicodarge/go-tools` |

`cmd/version` prints the version of the release it was built from.

## bump-checkers

`bump-checkers <subcommand> <arguments>` holds the two structured checks a merge guard runs on a pull request that changes a dependency lockfile or a tool-pin file. Each reads the complete base and head files, not the diff, and refuses anything it cannot positively classify as a version bump.

```text
bump-checkers lockfile [--manifests DIR] [--before TIME] [--min-release-age AGE] <path> <base file> <head file>
bump-checkers checksum [--urls FILE] <mapping file> <path> <base file> <head file>
```

| Subcommand | Judges | Reads from the network |
| --- | --- | --- |
| `lockfile` | `package-lock.json`, `npm-shrinkwrap.json` (`lockfileVersion` 2 and 3) and `pnpm-lock.yaml`: every new or changed entry must be what the npm registry publishes for that name and version, inside its range, not lower than the base, and the newest version published by `TIME` | `registry.npmjs.org`, 300 requests and 90 seconds in all, no redirect followed |
| `checksum` | A Dockerfile (`ARG <TOOL>_VERSION=` and `ARG <TOOL>_SHA256_<ARCH>=` lines) or a dotenv-style tool-pin file (the same lines with no `ARG` prefix): exactly one tool's version moves, up, and every changed digest is the one upstream publishes for it | `api.github.com` and `github.com` (their asset host after one redirect), 60 seconds in all |

Arguments:

- `<path>` is the repository path of the file, which decides how it is read. `lockfile` takes it from the file name (`package-lock.json`, `npm-shrinkwrap.json`, `pnpm-lock.yaml`). `checksum` accepts the last segment `Dockerfile` or a name ending in `.env` with something before it, and refuses any other, a bare `.env` included.
- `--before TIME` is the UTC instant (`YYYY-MM-DDThh:mm:ss`, optionally with fractional seconds, then `Z`) that a new version is held against: it must be the newest version the registry had published by `TIME` plus 300 seconds of clock skew. Without it, a change that brings in a new version is refused.
- `--min-release-age AGE` moves the cutoff of the newest-version rule back by `AGE`, for a repository that sets a minimum release age (pnpm `minimumReleaseAge`, Renovate `minimumReleaseAge`) and so regenerates its lockfile without any version younger than that: the new version may then be the newest one published at least `AGE` before `TIME` (still plus the 300 seconds). Only that alternative moves: the newest version the base already holds is allowed as before, every other rule is unchanged, and a version younger than `AGE` that the base does not hold is refused even when it is the newest. `AGE` is a whole number of minutes (pnpm's unit) when bare digits, or a whole number of up to 7 digits with a unit, `m`, `h`, `d` or `w` or its name, abbreviated or spelled out, in singular or plural (`3 days`, `72h`, `1 week`, `90 mins`, `2 hrs`), case-insensitive, with at most one space before the unit; at most 3650 days, and anything else is refused. A `TIME` whose cutoff leaves the years 1 to 9999 is refused as `FAIL: internal error (OverflowError)`. Without the option the age is zero.
- `<mapping file>` is the repository's tool table: a Python file of `Tool(prefix, repo, tag, assets[, checksums])` calls whose arguments are read as literal data and never executed. **Read it from the base ref, never from the head of the change being judged**: the head is what the check distrusts.
- Every file named on the command line is opened through its directory, so a symbolic link that leaves that directory fails closed, as does a recorded manifest in `DIR` that does.
- `--manifests DIR` and `--urls FILE` replace the network with recorded answers (`DIR` holds `<name with / as %2F>@<version>.json` manifests and `<name with / as %2F>.packument.json` packuments; `FILE` is a JSON object of `{url: {"status": n, "body": text}}`). They exist for tests: **never feed them data a pull request controls**, or the check judges the change against the answers the change brought.

`checksum` reads a tool's `{ubuntu}` placeholder (in its tag, asset or checksums template) from the file's single `RUBY_UBUNTU_VERSION` pin line, and refuses a tool that needs it when that line is missing or repeated. A new version is a downgrade when it is older by number, or a prerelease of the version it replaces, whatever the spelling (`2.0.0` to `2.0.0-rc.1`, `2.0.0-1`, `2.0.0rc1`, `2.0.0.rc1`, `2.0.0_rc1`); build metadata after `+` is ignored, and tokens that are not dotted numbers are compared run by run.

Exit codes: `PASS` and exit `0` for a change that is only a version bump; `FAIL: <reason>` and exit `1` for everything else, including a file that does not parse, a registry or a release that cannot be read, wrong arguments (`FAIL: usage: ...`) and an unexpected error (`FAIL: internal error (<name>)`). **A caller accepts a change only on exit code `0` and a first output line of exactly `PASS`**; anything else, a crash or a missing binary included, is a refusal.

A packument is read while it arrives and only its `name`, `time` and `versions` are kept, so the memory used does not grow with the size of a package's history. A packument over 64 MiB, a single member of it over 8 MiB of text, or a manifest over 8 MiB is refused; every answer is closed whether it was read or refused.

`go build -tags equiv ./cmd/bump-checkers` builds a variant with extra subcommands for driving the checks from an external test suite. It is never released.

## golangci-guard

`golangci-guard` keeps golangci-lint at zero tolerance. It replaces regular-expression hooks, which cannot tell a weakened setting from a strong one: the configuration is parsed and every key and value is checked against an allowlist, and anything not on it is refused.

```text
golangci-guard config [--require LINTER,...] [DIR|FILE ...]
golangci-guard scan-go FILE...
```

Both print `PASS` and exit `0`, or print one `FAIL: <path>: <reason>` line per refusal and exit `1`. A caller accepts only exit code `0`; a crash or a missing binary is a refusal.

### `config`

Each argument is a directory (the default is `.`) or a `.golangci.*` file in one. The directory must hold exactly one entry whose name starts with `.golangci.`, and it must be a regular file called `.golangci.yaml` or `.golangci.yml`: golangci-lint reads the first of `.yml`, `.yaml`, `.toml` and `.json` it finds, so a second file, a TOML or JSON file, a symbolic link or a directory with that prefix is refused. A directory with no configuration is refused too. Any other entry whose name starts with `.golangci.` makes the directory fail on purpose, an editor leftover such as `.golangci.yaml~` or `.golangci.yaml.orig` included: delete it.

The YAML is read through its node tree. These are refused wherever they appear: an anchor, an alias, an explicit tag, a merge key (`<<`), a key that is not a plain string (a sequence or mapping key, a number, a null), a duplicate key, a second document, a file that is empty, over 1 MiB, not UTF-8 or nested over 32 levels. Key names are exact and lower case. The parsed structure must then match this allowlist exactly:

| Path | Rule |
| --- | --- |
| top level | keys only `version`, `run`, `linters`, `issues`, `formatters`; `version`, `run`, `linters` and `issues` required |
| `version` | the string `"2"` |
| `run` | keys only `timeout`, `tests`, `build-tags`; `tests: true` required; `timeout`, if present, a positive duration string such as `5m`; `build-tags`, if present, a non-empty list of distinct names matching `[a-z][a-z0-9_-]*` |
| `linters` | keys only `enable`, `settings`, `exclusions`; so `default`, `disable` and anything else are refused |
| `linters.enable` | required; a list of distinct names matching `[a-z][a-z0-9_-]*`; must contain the default required linters (`bodyclose`, `errorlint`, `gosec`, `misspell`, `nolintlint`, `revive`, `unconvert`, `unparam`) and every `--require` linter; other linters may be added |
| `linters.exclusions` | required and exactly `{generated: disable}` |
| `linters.settings` | optional; keys only `gosec`, `nolintlint`, `govet` |
| `linters.settings.gosec` | exactly `{config: {global: {nosec: true}}}`, which makes gosec ignore its suppression comments; required whenever `gosec` is enabled; `includes`, `excludes`, `severity`, `confidence` and every other key are refused |
| `linters.settings.nolintlint` | keys only `require-explanation` and `require-specific` (each `true` if present) and `allow-unused` (`false` if present) |
| `linters.settings.govet` | keys only `enable` (a list of analyzer names) and `enable-all` (`true` if present); `disable` and `disable-all` are refused |
| `issues` | required and exactly `max-issues-per-linter: 0` and `max-same-issues: 0`, as the integer `0` |
| `formatters` | optional; keys only `enable` (a list of names); `exclusions`, `settings` and anything else are refused |

Booleans are the literals `true` and `false`; `True`, `yes` and a quoted string do not count. Settings of any other linter (`staticcheck.checks`, `revive.rules`, ...) are refused: to allow one, add it to the allowlist in `internal/golangciguard/config.go` with a test.

`--require` adds linters to the default required set (it may be given several times, each with a comma-separated list); it never removes one, so a configuration missing a default linter is refused whatever `--require` says.

Build constraints: golangci-lint lints one environment per run (the runner's architecture, cgo on or off, its own toolchain's release tags), so the guard also walks the Go files under the directory and accepts a file only when every run lints it. It is an allowlist:

- a `//go:build` or `// +build` line may name only `linux`, `unix`, `gc` and the entries of `run.build-tags`, none of them under an odd number of negations. `cgo`, any other GOOS or GOARCH (`amd64` and `arm64` included), `go1.N`, `amd64.v1`, `goexperiment.*`, `ignore`, `tools` and any unknown tag are refused, as are `!linux`, `!unix`, `!gc` and a negated `run.build-tags` entry (`//go:build !integration` while `build-tags: [integration]`), which setting the tag would take out of the lint. More than one `//go:build` line is refused;
- a file name may carry no `_GOOS`, `_GOARCH` or `_GOOS_GOARCH` suffix other than `_linux.go` and `_linux_test.go`, judged by the toolchain's own list of systems and architectures;
- a file that imports `"C"`, or an import path with a `testdata` element, is refused;
- a nested module (a subdirectory with a go.mod that is a regular file) is not entered by the `golangci-lint run` from the directory above, and no other run lints it, so a nested module that holds a Go file or a symbolic link to a directory is refused; one that holds neither (a `tools/<name>` module with only a go.mod and a go.sum) is accepted. A go.mod that is not a regular file is refused;
- a Go file under a directory starting with `_` or `.`, or named `vendor`, is refused: the go tool skips those directories, yet they stay importable. `testdata` directories are not walked, and `.git` is ignored;
- a symbolic link to a directory is refused, because the walk does not follow it; a `.go` entry that is not a regular file is refused; files starting with `_` or `.` are ignored, as the go tool ignores them;
- every go.mod under the directory, nested modules and the directories the go tool skips included, is parsed strictly, so a directive the parser does not know is refused. An `ignore` directive is refused: it hides a directory from `./...`. A go.mod inside a directory named `testdata`, `vendor` or starting with `_` or `.` is refused. A `replace` whose target is a local path (`./x`, `../x`, `/x`) is refused unless the path stays inside the directory, goes through no `testdata`, `vendor`, `_` or `.` directory and no symbolic link, and holds a go.mod: it names a nested module, which the rule above allows to hold no Go file;
- a `go.work` or `go.work.sum` anywhere under the directory, `testdata` included, is refused: a workspace changes which modules a run lints.

golangci-lint runs are expected on linux: `linux`, `unix` and `gc` are treated as always true, so a lint run on another operating system is outside what the guard models.

A file whose header cannot be parsed is refused. A refusal names the path and the offending term, relative to the directory the guard was given.

Consumers lose the following: generator scripts (`//go:build ignore`) and `tools` files go out of the Go sources, or to a nested module that holds no Go file; `_windows`, `_darwin` and architecture-specific files, cgo and `go1.N` constraints are not accepted anywhere under the directory; a tag a file needs is listed in `run.build-tags`, never negated; `ignore` directives, workspaces, and `replace` targets under `testdata` or outside the directory are not accepted, and a module under `testdata` (a fixture with its own go.mod) goes elsewhere.

The guard judges the configuration file and the Go sources only. The command line that runs golangci-lint is outside its reach and must stay `golangci-lint run`, with no flag that weakens it (`--issues-exit-code`, `--new-from-rev`, `--disable`, `--config`, `--no-config`, `--build-tags`).

### `scan-go`

Judges each Go file in two passes.

The raw bytes are read line by line, and a line is refused wherever it is, in a comment or inside a string or raw string literal, when (after optional spaces or tabs) it starts with `// Code generated` and a space, or is exactly `// Created by cgo - DO NOT EDIT`. The first is the header with which revive, staticcheck, unused and ineffassign recognise a generated file and skip it; the second is the line with which staticcheck and unused recognise cgo output. A consumer with real generated code keeps it out of the linted tree; `linters.exclusions.generated: disable` does not make those linters lint a file that carries the header.

The file is then tokenized, and a comment (line or block) is refused when:

- it holds `nolint` or `nosec` (golangci-lint's `//nolint` and gosec's `#nosec`), in any case and with any spacing between the comment marker and the word;
- it starts with `//line` or `/*line`, in any case and at any column: a `//line` directive makes golangci-lint's cgo processor drop a finding whose position it maps into a file named like cgo output (`//line _cgo_gotypes.go:1`);
- it holds `Code generated` or `DO NOT EDIT`, in any case: unparam skips a file whose first comment group holds either, so the guard refuses them in any comment of the file;
- it is a revive directive written with white space after the marker (`// revive:disable`, `//\trevive:enable`, `/* revive:disable */`; any case): revive reads `^//[\s]*revive:`, so the spaced form silences it as the unspaced one does. This is the one place where a space after the marker still makes a directive; prose such as `// Note: revive: ...` or `// revive is a linter` stays accepted;
- it has the shape of a tool directive, a marker (`//` or `/*`) directly followed by a letter, then letters, digits, `_`, `.` or `-`, then a colon (`//lint:ignore`, `//lint:file-ignore`, `//revive:disable`, `//go:linkname`, `//exhaustive:ignore`, `//permit:x`; any case), unless it is `//go:build`, `//go:generate` or `//go:embed` followed by a space, a tab or the end of the comment. The legacy `// +build` line has a space and no colon, so it stays accepted, and so does prose such as `// note: ...` or `// see https://example.com`. The refusal is by shape, so it covers the directives of linters that are not named anywhere in this repository; `//TODO: later` and `//https://example.com` are refused too: write the space.

A comment that merely mentions `nolint` or `nosec`, such as `nolintlint` in prose, is refused on purpose: the guard does not try to tell a directive from a sentence. String, raw string and rune literals are not comments and are ignored by the tokenized pass. A file that cannot be read, is not a regular file, is over 32 MiB or cannot be tokenized (an unterminated comment or string, an illegal character) is refused. A refusal names the real line of the file.

### Using the hooks

```yaml
repos:
  - repo: https://github.com/nicodarge/go-tools
    rev: vX.Y.Z
    hooks:
      - id: golangci-config-guard
      - id: go-no-suppression
```

`rev` is a release tag. `golangci-config-guard` runs on every commit and checks the configuration in the repository root (`args: ["--require", "a,b,c"]` adds required linters; `args: [dir]` checks another directory). `go-no-suppression` runs on the Go files being committed. Both are declared for the `pre-commit` and `manual` stages, so a CI job running the `manual` stage re-runs them. The hooks use `language: golang`: pre-commit builds the binary from the tagged source, so a Go toolchain that satisfies `go.mod` must be available.

This repository runs the same two hooks from its own working tree (`go run ./cmd/golangci-guard`), so a change to the guard is checked by the guard.

## app-token

`app-token` replaces `actions/create-github-app-token` in a workflow: it mints a GitHub App installation token from the App's private key, and revokes it. It uses the standard library only.

```text
app-token mint [--client-id ID | --app-id ID] [--owner OWNER] [--repositories A,B] [--permission NAME=LEVEL ...] [--private-key-file FILE]
app-token revoke [--token-file FILE]
```

`mint` signs an RS256 JWT (`iat` 60 seconds in the past, ten minutes to `exp`, `iss` the client ID or App ID), looks the installation up, and posts to `/app/installations/{id}/access_tokens` with the `repositories` and `permissions` asked for. It prints `::add-mask::<token>` before it writes the token anywhere, then writes `token`, `installation-id` and `app-slug` (the `app_slug` of the installation answer) to `$GITHUB_OUTPUT` (to the standard output, after the mask line, when it is unset). A missing or unusable slug is a warning and leaves `app-slug` out; any other failure exits `1` and nothing is exposed: the mask line may already be out, and a token that was created is revoked. If the outputs cannot be written, `mint` revokes the token it just created before it exits `1`.

The lookup and the token request are retried together, as the action does: up to three times, after 1, 2 and 4 seconds, on a `5xx` answer or a transport error, and never on a `4xx`. The 60 second limit of the command bounds the retries.

| Action input | `app-token mint` |
| --- | --- |
| `client-id`, `app-id` | `APP_TOKEN_CLIENT_ID`, or `--client-id` / `--app-id`; exactly one |
| `private-key` | `APP_TOKEN_PRIVATE_KEY`, or `--private-key-file`; never an argument; a literal `\n` is read as a newline. PKCS#1 (`RSA PRIVATE KEY`) and PKCS#8 (`PRIVATE KEY`) RSA keys |
| `owner` | `--owner` |
| `repositories` | `--repositories`, separated by commas or newlines; `OWNER/NAME` is accepted when `OWNER` is the resolved owner |
| `permission-<name>` | `--permission <name>=<read\|write\|admin>`, repeatable; names are lowercased, and `pull-requests` and `pull_requests` are the same |
| `enterprise` | not supported |
| `skip-token-revoke`, post step | `app-token revoke` in a later `if: always()` step |
| output `token`, `installation-id`, `app-slug` | the same names in `$GITHUB_OUTPUT` |

Scope, as in the action: with neither `--owner` nor `--repositories`, the token covers the repository named by `GITHUB_REPOSITORY`; with `--repositories` alone, those repositories of `GITHUB_REPOSITORY_OWNER`; with `--owner` alone, every repository the installation holds. The installation is looked up on the first repository when there is one, else on the owner (`/orgs/{owner}/installation`, then `/users/{owner}/installation` on a 404). `GITHUB_API_URL` replaces `https://api.github.com`; it must be `https`, except for a loopback host. A redirect is never followed. `GITHUB_REPOSITORY_OWNER` and `GITHUB_REPOSITORY` are checked like `--owner` and `--repositories`: `.` and `..` are refused.

`revoke` deletes the token in `APP_TOKEN` (or in `--token-file`) with `DELETE /installation/token`. An empty token is a notice and exit `0`, so a step after a failed mint does not fail; a `401` means the token is already revoked or expired and is exit `0` too. Like the action's post step, any other failure of the call (a `5xx`, a `403`, a network error) is a `::warning::app-token: token revocation failed: <message>` and exit `0`: a token that cannot be revoked expires within the hour. `revoke` does not retry, and does not know when the token expires.

Exit codes: `0` success, `1` failure (`revoke`: an invalid input, never a failed call), `2` usage. Error messages never hold the private key, the JWT or the token; a GitHub error shows its status and a truncated `message` only.

```yaml
      - name: Install app-token
        env:
          VERSION: vX.Y.Z
          SHA256: <digest of app-token_linux_amd64 from SHA256SUMS of that release>
        run: |
          set -euo pipefail
          curl -fsSLo "${RUNNER_TEMP}/app-token" "https://github.com/nicodarge/go-tools/releases/download/${VERSION}/app-token_linux_amd64"
          echo "${SHA256}  ${RUNNER_TEMP}/app-token" | sha256sum -c -
          chmod +x "${RUNNER_TEMP}/app-token"
      - name: Mint an app token
        id: app_token
        env:
          APP_TOKEN_CLIENT_ID: ${{ secrets.APP_ID }}
          APP_TOKEN_PRIVATE_KEY: ${{ secrets.APP_PRIVATE_KEY }}
        run: '"${RUNNER_TEMP}/app-token" mint --permission contents=write'
      - name: Use it
        env:
          GH_TOKEN: ${{ steps.app_token.outputs.token }}
        run: gh pr list
      - name: Revoke the token
        if: always()
        env:
          APP_TOKEN: ${{ steps.app_token.outputs.token }}
        run: '"${RUNNER_TEMP}/app-token" revoke'
```

The digest is the one in `SHA256SUMS` of the release, taken into the workflow's repository by a reviewed change: see [Consuming a release](#consuming-a-release).

## netbox-cable-sync

`netbox-cable-sync` derives the physical cables of a network from a UniFi Network controller and keeps them in NetBox, so NetBox's cable traces and topology views show the real network. It uses the standard library only.

```text
netbox-cable-sync [--apply] [--prune] [--unifi-url URL] [--unifi-site SITE] [--unifi-api-path PATH]
                  [--unifi-ca-file FILE] [--netbox-url URL] [--netbox-ca-file FILE] [--tag SLUG]
```

| Setting | Flag | Environment | Default |
| --- | --- | --- | --- |
| UniFi base URL | `--unifi-url` | `UNIFI_URL` | required |
| UniFi API key (read-only), sent as `X-API-KEY` | none | `UNIFI_API_KEY` | required |
| UniFi site | `--unifi-site` | `UNIFI_SITE` | `default` |
| UniFi Network application path | `--unifi-api-path` | `UNIFI_API_PATH` | `/proxy/network` (UniFi OS); an empty variable counts as unset, `--unifi-api-path ""` selects a standalone controller |
| CA bundle for the UniFi certificate | `--unifi-ca-file` | `UNIFI_CA_FILE` | system roots |
| NetBox base URL | `--netbox-url` | `NETBOX_URL` | required |
| NetBox API token | none | `NETBOX_TOKEN` | required |
| CA bundle for the NetBox certificate | `--netbox-ca-file` | `NETBOX_CA_FILE` | system roots |
| Tag carried by the cables the tool owns | `--tag` | `NETBOX_CABLE_TAG` | `unifi-sync` |

The two secrets are read from the environment only, so they never appear in a process list; no plan line or error holds them. A URL must be `https` unless its host is a loopback address and must hold no credentials; a redirect is never followed. A NetBox token starting with `nbt_` (v2) is sent as `Authorization: Bearer`, any other as `Authorization: Token`.

### What it reads

The paths are `<api-path>/api/s/<site>/stat/device` and `<api-path>/api/s/<site>/stat/sta`. The site and the path segments may not be `.` or `..`.

- **LLDP links**: every wired `lldp_table` entry of every UniFi device. A link seen from both sides is one link. A side's own port is named from its `port_table`; the neighbour's port is resolved from the announced `port_id` or `port_descr` against the neighbour's `port_table` (case, spaces, a leading `local` and `_` for `+` ignored, so `SFP_ 5` is `SFP+ 5`), then, when that names no port (a MAC), from the neighbour's own entry for this device. A neighbour that is not a UniFi device is kept when it announces a port name.
- **Wired clients**: each `is_wired` client, on the port `sw_port` of the switch `sw_mac`. A client with a locally administered MAC (virtual NICs) is skipped and counted in one `unmatched` line. A host that is both an LLDP neighbour and a client is one link, taken from LLDP.

### What it maps

| UniFi | NetBox |
| --- | --- |
| A device (its `mac` or an `ethernet_table` address) | The one device with an interface carrying that MAC, whatever the interface type |
| A client | The one `dcim` interface carrying the client's MAC in `primary_mac_address`, `mac_addresses` or the legacy `mac_address`; `virtual`, `bridge`, `lag` and wireless (`ieee802.11*`) interfaces, interfaces marked connected and virtual machine interfaces are never cable ends |
| A port | The interface of that device carrying UniFi's default name of the port: `Port <port_idx>` for copper, and for an SFP-class port (`SFP`, `SFP+`, `SFP28`, `QSFP+`, `QSFP28` media) `<media> <n>`, `n` being the rank of the port among the device's ports of that media by `port_idx` (on a Pro Max 24, `port_idx` 25 and 26 are `SFP+ 1` and `SFP+ 2`; on an all-SFP+ switch `port_idx` 1 to 8 are `SFP+ 1` to `SFP+ 8`). Which of the two schemes a device follows is read from its own ports: if an SFP-class port is named `Port <its port_idx>` (a Pro HD 24 PoE calls its SFP+ ports `Port 25` to `Port 28`) all its ports are `Port <port_idx>`; if one is named by its rank, rank names apply. When neither holds (every SFP-class port renamed) or both do, the names cannot be told: those ports are left out and reported, and the device's cables are kept out of `--prune`. A port the table does not list keeps the LLDP port name, else `Port <idx>`. The UniFi `port_table[].name` is the interface's `label` when it differs from that default, and is set only when the interface is created: an existing interface is never modified, and renaming a port in UniFi never creates another interface |

A missing port interface of a UniFi device is created with that name and label, typed from the port's `media`: `GE` `1000base-t`, `2.5GE` and `2P5GE` `2.5gbase-t`, `5GE` `5gbase-t`, `10GE` `10gbase-t`, `SFP` `1000base-x-sfp`, `SFP+` `10gbase-x-sfpp`, `SFP28` `25gbase-x-sfp28`, `QSFP+` `40gbase-x-qsfpp`, `QSFP28` `100gbase-x-qsfp28`, anything else `other`. An end that matches no NetBox device or interface, or several, is reported as `unmatched`; the interface of a client or of a neighbour UniFi does not manage is never created. UniFi devices sharing a MAC are left out, as neighbours and as the local side of LLDP. NetBox device and interface names are matched after the same printable-text cleaning as the controller's.

### What it writes

By default it only prints the plan, one line per item, then a `summary:` line:

| Line | Meaning |
| --- | --- |
| `create interface`, `create cable` | Written with `--apply`; a cable carries the tag, created if missing |
| `delete cable` | A tagged cable whose link is gone from UniFi, or that blocks a changed link; only with `--prune` |
| `stale cable` | The same without `--prune`: nothing is deleted |
| `kept cable` | A tagged cable `--prune` keeps because its absence from UniFi proves nothing: a port of it is on a link UniFi reports unreliably (an unresolvable LLDP neighbour or port, a client on a switch UniFi does not list, an unmatched or ambiguous link), a port of a device that is not connected (`state` other than 1), or an end UniFi does not manage whose MAC was not seen on any port now (an offline client leaves the controller's lists without being unplugged) |
| `conflict` | A cable without the tag on an end (never touched), a stale cable blocking the link without `--prune`, or a port carrying several links (several clients behind one port): no cable is derived |
| `unmatched` | Anything UniFi reports that cannot become a link: an end NetBox does not have or has several of, an unresolvable neighbour, a skipped or disconnected device |

The tool only ever deletes cables carrying the tag, and only with `--prune`; it never modifies one. While the tag does not exist there is no cable to look up, and `--apply` creates it only when a cable is created. A second run on an unchanged network writes nothing. An empty UniFi device list is refused, and a device that is offline stops announcing its links, so run `--prune` only when the controller reports the whole network.

`--apply` writes the tag and the interfaces, then the cables that replace nothing, then the stale cables, then each replacement (delete, then create). Exit codes: `0` the plan was made and, with `--apply`, written; `1` a write failed (the other writes are still attempted; a cable whose tag, interface or replaced cable could not be written is skipped and counted); `2` a configuration error or a failed read from either API. `-h` prints the usage and exits `0`. Text from the controller (names, labels, LLDP fields) is cut to printable characters and bounded in length before it is printed or stored.

A deployment needs a read-only UniFi API key and a NetBox token allowed to view `dcim.interface`, `dcim.cable` and `extras.tag`, to add `dcim.interface`, `dcim.cable` and `extras.tag`, and, for `--prune`, to delete `dcim.cable`.

## claude-pr-review-guard

`claude-pr-review-guard` is a Claude Code hook that stands between a session and `gh pr create` / `gh pr ready`, and between a session and a `git push` that goes around the pre-push review gate. It parses the Bash command as shell (`mvdan.cc/sh`, bash grammar) and decides on the syntax tree, so it follows what the shell would run instead of matching text.

One binary serves two hooks. It acts only when `CLAUDE_CODE_ENTRYPOINT` is `cli`, because managed settings also reach unattended `claude -p` runs that follow no verdict flow; any other value exits `0` before the payload is read.

| Hook | Event | Does |
| --- | --- | --- |
| `PreToolUse`, matcher `Bash\|Monitor` | a Bash or Monitor call (both carry the shell command in `tool_input.command`) | Refuses a pull request opened or readied without a clean recorded verdict for the pushed tip, and a push that skips the hooks |
| `SubagentStop` | a `pr-reviewer` subagent ends | Records the verdict its report states, against the commit its `Verdict` clause names |

### Contract

The payload is the hook JSON of Claude Code on standard input.

- `PreToolUse`: exit `0` lets the call through and prints nothing; exit `2` refuses it and prints `Refused: <reason and fix>` on standard error. Exit `1` would let a call through, so every failure of the hook itself, a payload that is not JSON or not an object and a Bash call without a command included, exits `2`.
- `SubagentStop`: exits `0` for every payload that reads as `SubagentStop`. A recorded or skipped verdict is reported as `{"systemMessage": "..."}` on standard output; a truncated payload whose top-level `hook_event_name` is `SubagentStop`, with no top-level `tool_name` before the cut, is ignored.
- It runs `git` (and `gh pr view` for `gh pr ready <number|url|branch>`) from `PATH`, and `pr-review-record` from `PATH` to record a verdict.
- A hook that Claude Code kills on its own timeout exits with a code that lets the call through, so a run has a deadline of its own (`hookDeadline`) that bounds the whole run, whatever phase it is in (the first look at the text, the parse, the passes over the tree, the walk, the `git` calls of the judgement): the work runs on a goroutine, and when the deadline passes the call is refused and what the goroutine is still doing is abandoned. A child process that the abandoned goroutine started (`git`, `gh`) may outlive the hook: the run is not waited for. A `pr-reviewer` verdict being recorded is let through at the deadline instead, as every failure of that path is; a SubagentStop payload that has not been read and parsed by the deadline is not yet known to be one and is refused. At most `maxEntries` distinct calls are judged per command; more are refused.
- A hook that the kernel or the memory cap of Claude Code commands kills exits with a code (137) that `claude-hook-fail-open` passes through as non-blocking, so the guard bounds its own memory and refuses first.
  - A command over `maxCommandBytes` (1 MiB) and a payload over `maxPayloadBytes` (8 MiB, which holds a command of `maxCommandBytes` with every byte JSON-escaped) are refused before the command is analysed. A payload the guard cannot read whole (over the cap, or truncated) exits `0`, unrecorded, only when its top-level `hook_event_name` is `SubagentStop` and no top-level `tool_name` precedes the cut: a command never is exempt, whatever its text or its nested keys say.
  - The caps bound a command, not the structure of a payload: JSON within the cap is decoded whole, and a payload of 8 MiB made of small nested objects held about 390 MB at its peak when measured on 2026-12-12. Only the watchdog bounds that.
  - The watchdog (`WatchMemory`, started by `main`) samples the memory the Go runtime holds (`/memory/classes/total:bytes` minus `/memory/classes/heap/released:bytes`) every 5 ms and, above its budget, prints `Refused: ...` on standard error and exits `2`. Claude Code runs a command in a scope capped at a share of the machine's memory (`CLAUDE_COMMAND_CAP_MEMORY_MAX` in the managed settings), so the budget is the smaller of 512 MiB and 70% of the tightest `memory.max` from the cgroup of the process (`/proc/self/cgroup`, cgroup v2) up to the root; a cgroup that cannot be read, or that holds no cap, leaves 512 MiB. The soft limit (`debug.SetMemoryLimit`) is 75% of the budget, so the collector works harder before the guard gives up.

```json
{
  "hooks": {
    "PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "/usr/local/bin/claude-pr-review-guard"}]}],
    "SubagentStop": [{"hooks": [{"type": "command", "command": "/usr/local/bin/claude-pr-review-guard"}]}]
  }
}
```

### What it refuses

In a clone with a `nicodarge/*` repository among its remotes (HTTPS with or without credentials or a port, or SSH with any host alias; the fetch and the push URL of every remote, not only `origin`, and a remote that is the path of another clone on this machine that has one):

- `gh pr create`, `gh pr new`, `gh pr ready`, and a `gh api` call that opens or readies a pull request (a `POST` or a call that sends fields or a body to `repos/<owner>/<repo>/pulls`, or a GraphQL `createPullRequest` / `markPullRequestReadyForReview` mutation), unless the newest line for the branch in `<git-common-dir>/pr-review-verdict` (`<branch> <sha> <verdict> <merge base>`) is `clean` for exactly the branch tip and that tip is what `<branch>@{upstream}` or `refs/remotes/<remote>/<branch>` of such a remote holds. The branch is the checked-out one, `--head`, the `head` field of the API call, or, for `gh pr ready <number|url|branch>`, the head `gh pr view` reports. `-R` and `GH_REPO` naming another `nicodarge` repository than the clone's, a head owned by another fork, and a call that names a `nicodarge` repository outside any clone are refused too.
- `git push` around the pre-push gate: `--no-verify` or any abbreviation git accepts, an argument of the push that is built at run time and starts with a dash or with the expansion (`git push $F`, `git push "$@"`, `git push $(echo --no-verify)`; a variable the command sets once to a plain word before the push, `B=feat; git push origin "$B"`, is read as that word, when the assignment runs in the shell of the command, once, outside a subshell, substitution, pipeline, condition, loop, branch, the right side of `&&` or `||` and the background, and unless the command defines a function, evaluates text, installs a `trap`, or holds the name `IFS` or `PROMPT_COMMAND` anywhere in its text but in `unset IFS`, which can change or split it), `CLAUDECODE` emptied or unset for the push (`CLAUDECODE= git push`, `env -u`, `env -i`, `unset`, `export -n`, `declare +x`, `read`, `printf -v`, `for CLAUDECODE in`, `exec -c`, and `sudo`, `doas`, `su` and `runuser` without `-E`, which usually start a command in a clean environment) with the name built at run time counting as the name, `core.hooksPath` given by `-c`, `--config-env` or `GIT_CONFIG_*` or set by `git config` (`git config set` and `unset` included), a configuration that includes another file (`include.path`, `includeIf.*`) or sets `init.templateDir`, a git alias that pushes or whose value starts with `!` (the shell command it holds is read too) or is built at run time, a configuration key built at run time, `git send-pack`, a push to a `nicodarge/*` URL from any clone, and a git directory or work tree redirected away from the working directory (`--git-dir`, `--work-tree`, `GIT_DIR`, `GIT_WORK_TREE`). It is refused whatever clone it targets when the directory it runs in cannot be determined.
- A string that `git` or `gh` runs as a command is read as shell, with the same recursion `bash -c` gets: `rebase -x`/`--exec`, `bisect run`, `submodule foreach`, the `filter-branch` filters, `difftool -x`/`--extcmd`, `--upload-pack`, `--receive-pack`, `--exec`, `clone -u`, an `ext::` URL, the configuration keys `core.sshCommand`, `core.editor`, `core.pager`, `core.askPass`, `core.fsmonitor`, `sequence.editor`, `diff.external`, `credential.helper`, the keys that name a section, a name the user picks and a variable (`credential.<url>.helper`, `filter.<name>.clean`, `.smudge` and `.process`, `diff.<name>.textconv` and `.command`, `gpg.<format>.program`, `difftool.<tool>.cmd` and `.path`, `mergetool.<tool>.cmd` and `.path`, `merge.<name>.driver`, `trailer.<alias>.command` and `.cmd`, `tar.<format>.command`, `remote.<name>.receivepack` and `.uploadpack`, `pager.<command>`, `browser.<tool>.cmd` and `.path`, `man.<tool>.cmd` and `.path`, `guitool.<name>.cmd`, `submodule.<name>.update`) and the flat `gpg.ssh.defaultKeyCommand`, `core.alternateRefsCommand`, `uploadpack.packObjectsHook`, `gc.recentObjectsHook`, `interactive.diffFilter`, `imap.tunnel`, `sendemail.smtpServer`, `sendemail.toCmd` and `sendemail.ccCmd` (also `sendemail.<identity>.…`), the name part possibly empty (`credential..helper`), given by `-c` or written by `git config`, and the variables `GIT_SSH_COMMAND`, `GIT_SSH`, `GIT_EDITOR`, `GIT_SEQUENCE_EDITOR`, `GIT_PAGER`, `PAGER`, `EDITOR`, `VISUAL`, `GIT_EXTERNAL_DIFF`, `GIT_ASKPASS`, `SSH_ASKPASS`, `GIT_PROXY_COMMAND`, `GH_PAGER`, `GH_EDITOR`, `GH_BROWSER` and `BROWSER`, set by `export`, `declare`, `typeset`, `readonly` or `local` with the assignment bare or quoted whole (`export "GIT_EDITOR=gh pr create --fill"`: the parser keeps it as a word, the guard reads it as the assignment it is, as it does the bare one), also behind `builtin`, `command` and `command -p`, and with the name of the builtin quoted or escaped (`builtin export GIT_EDITOR=...`, `"export" ...`). A push around the hooks in one is refused. An append (`+=`) to one of those variables, or to a half of a `GIT_CONFIG_*` pair, is refused in a `nicodarge/*` clone whatever else the command spells, because the guard does not join the pieces: `GIT_EDITOR='gh pr'; GIT_EDITOR+=' create --fill'` is two harmless words to it. So is a command variable given a value that holds its own old one (`GIT_EDITOR="$GIT_EDITOR create --fill"`, whatever precedes the expansion in the value). Such a hit is added to the next command that runs, in the directory that command runs in: for `git` after `-C`, `--git-dir` and `GIT_DIR`, for another command after `cd` and `pushd` (a directory the hook cannot determine is refused), so a call into a `nicodarge/*` clone from a directory that is not one is refused. In a command that spells a push or the opening of a pull request, `GIT_CONFIG_GLOBAL` and `GIT_CONFIG_SYSTEM` set to anything but `/dev/null`, and `HOME` and `XDG_CONFIG_HOME` set to anything but themselves, are refused the same way: the file they name may be one the command wrote, and a `HOME` moved, emptied, removed or set to `/dev/null` leaves git without the global `core.hooksPath` that installs the pre-push gate. "Themselves" is decided from the parsed word: a lone `$HOME` or `${HOME}`, quoted or not, and an unquoted `~` for `HOME`; `'$HOME'`, `"~"`, `\~`, `\$HOME`, `${HOME:-x}` and `$HOME/x` are other values. The same variables removed or given a value the hook does not read are refused in such a command: `unset`, `env -u`, `env --unset`, `export -n`, `declare +x`, `read`, `mapfile`, `printf -v` and `for HOME in` (a name with an index, `HOME[0]`, or built from a variable, `H=HOME; unset $H`, counts), an array (`HOME=(/x)`), an append (`HOME+=/x`, even of itself), `readonly`, an arithmetic that names it (`((HOME=1))`, `let HOME=1`, `for ((HOME=0; ...))`, `$((HOME++))`), a parameter assignment (`: ${HOME:=/x}`), a quoted `let` (`let "HOME=1"`, `let HO'ME=1'`, read as the shell resolves its quotes), an array subscript or slice (`a[HOME=1]=x`, `a=([HOME=1]=x)`, `${a[HOME=1]}`, `${x:HOME=1}`, `[[ -v a[HOME=1] ]]`, `[ -v 'a[HOME=1]' ]`, `test -R ...`), the subscript in a quoted or named word (`declare 'a[HOME=1]=x'`, `read 'a[HOME=1]'`, `printf -v 'a[HOME=1]' x`, `unset 'a[HOME=1]'`), a `[[ ... -eq ... ]]` operand, an expansion that forms the name of what an arithmetic expression assigns (`x=HOME; let "$x=1"`, `let 'a[$x=1]=1'`, `(( ${x}ME=1 ))`), an integer variable given such a value (`declare -i x; x=HOME=1`), and a name reference to it, bound with the name (`declare -n r=HOME`), before (`r=HOME; declare -n r`) or after (`declare -n r; r=HOME`), or bound by `read` or `printf -v` (`declare -n r; read r <<< HOME; r=/x`). In a command that spells a push or a pull request open, holds an arithmetic context (`((`, `$((`, `$[`, `let`, a comparison operator, a subscript, an integer variable, `${!x}`) and spells an assignment of `HOME` or `XDG_CONFIG_HOME` in any text, the subscript of the name nested or not (`x='HOME[a[1]]=1'; ((x))`, `x='HOME=1'; ((x))`, `declare -i x; read x <<< HOME=1`, `x='a[HOME=1]'; echo ${!x}`), the state is hidden whatever the shell evaluates the text with. The same holds for a command that sources a file, runs a script file (`bash f`, `bash < f`, a word with a `/` that is not a path into `/usr/bin`, `/usr/sbin`, `/bin` or `/sbin` (`./f`, `d/f`, `/tmp/f`, `~/f`, `-o ./out.json`, and a path into them with a `.`, `..` or empty segment, `/usr/bin/../../tmp/f`) or that ends in `.sh`, also behind any wrapper the guard parses: `env`, `nohup`, `command`, `timeout`, `nice`, `setsid`, `exec`, `xargs`, `sudo`, `stdbuf`, `ionice`, `flock`, `taskset`, `chrt`) or evaluates a run-time word and spells such an assignment or the bare name `HOME` or `XDG_CONFIG_HOME` (not after a `$`): the file may be the one that writes or removes it (`printf 'HOME=/x\n' > f; . ./f`, `printf 'unset HOME\n' > f; . ./f`). An integer attribute given through an option built at run time (`declare -$o x`, `declare $o x`, `local -${o}i x`) counts as an integer declaration. The builtins read for what they change (`cd`, `pushd`, `popd`, `unset`, `read`, `mapfile`, `getopts`, `printf -v`, `let`, `set`, `shopt`, `alias`, `trap`, `eval`, `source`, `.`) are read the same behind any chain of `builtin` and `command` with their literal `-p` (repeated, `-pp`, as bash accepts it) and `--` (`command . ./f`, `builtin unset HOME`, `command -pp unset HOME`); a run-time or glob word, `-v` and `-V` (which print), or any other command behind them leave the call as it was. A hidden state is judged at `source`, `.`, `eval` and `find` too, and a command that defines a `trap` (the word as a command, quoted or split, behind any chain of `builtin` and `command` with their options, also in an `eval` or a `bash -c` string) or assigns `PROMPT_COMMAND` next to one is refused in every directory (the trap may run at any time, in any directory); the word in a message, a pattern or a comment is not one. A command that also sources a file, runs a script file (`bash f`, `bash < f`, a word with a `/` that is not a path into `/usr/bin`, `/usr/sbin`, `/bin` or `/sbin` (`./f`, `d/f`, `/tmp/f`, `~/f`, `-o ./out.json`, and a path into them with a `.`, `..` or empty segment, `/usr/bin/../../tmp/f`) or that ends in `.sh`, also behind any wrapper the guard parses: `env`, `nohup`, `command`, `timeout`, `nice`, `setsid`, `exec`, `xargs`, `sudo`, `stdbuf`, `ionice`, `flock`, `taskset`, `chrt`) or evaluates a run-time word holds a script the guard cannot read, which may set the trap itself: there the word `trap` or `PROMPT_COMMAND` anywhere in the text counts. Such a hit counts as targeting a `nicodarge/*` repository when the command mentions `nicodarge` or `GH_REPO`, so it is refused in any clone then. The `$LOCAL`, `$REMOTE`, `$BASE` and `$MERGED` of a `difftool.<tool>.cmd` or `mergetool.<tool>.cmd` value are words, not text built at run time; any other value that cannot be read is refused with its key and its length in bytes (the value may hold a secret).

Ordinary commands this refuses in a `nicodarge/*` clone: `PAGER+=' -R'`, `EDITOR="${EDITOR:-vi}"` and any other command variable given a value that holds its old one; `HOME=<dir>`, `XDG_CONFIG_HOME=<dir>` or `GIT_CONFIG_GLOBAL=<file>` in a command that also spells a push or `pr create` (in a commit message too, and with a clean verdict); and `HOME=<dir> gh api repos/<o>/<r>/pulls/3`, which is a GET that names `pulls`. A script run by a path next to a push and a bare `HOME` is refused too, in a clone of ours (`./check.sh; git commit -m "fix HOME detection"; git push`, `./deploy.sh --target HOME; git push`, `HOME=$HOME ./test.sh; git push`). A value that starts with the expansion (`PAGER="$PAGER -R"`) in a command that also spells a push or the opening of a pull request is refused in every directory, by the rule on a command word built at run time. A name reference to a run-time name (`f() { local -n ref=$1; ref=x; }; f v`) in a command that also spells a push or a pull request open is refused in a clone of ours. So is a bare `HOME` or `XDG_CONFIG_HOME` in an arithmetic expression, which may assign it (`$((HOME+1))`, `[[ HOME -eq 1 ]]`), an associative array keyed by one (`declare -A a=([HOME]=1)`, where the key is text), an expansion followed by an assignment operator in one (`(( $a = 1 ))`), and a command with such a context that spells `HOME=` in any text, a self-assignment (`export HOME=$HOME; ((i++))`) or a message included (`git commit -m 'HOME=1'; let n=n+1; git push`, `echo HOME=x; a[0]=1; git push`: the context is `((`, `$((`, `$[`, `let` as a word, a comparison operator, a `name[` subscript, an integer variable or `${!`). A command that sources a file and names `HOME` bare (`source env.sh; echo HOME; git push`) is refused in a clone of ours too. A hidden assignment inside a subshell or a command substitution (`x=$(HOME=/x; echo y)`, `(HOME=/x; echo y)`) or in front of a function call refuses the commands of that subshell or function in a clone of ours, though it does not leave it. A script string given to another command that does not parse (`timeout 5 psql -c 'select 1'`, `bash -c 'select 1'`) is skipped when its own text spells no push or pull request open and trips none of the first look and the command as a whole spells no pull request, push or git or gh call (what production reads); a command or a string that trips the first look (a `+=` of a command variable, a moved home) and does not parse is refused, whatever else the command holds. While a state is hidden (`PAGER+=' -R'; sudo -u postgres psql -c 'select 1'`), a skipped string, and a here-string given to a shell that does not parse, is judged at a directory that is not known, since it may `cd`, `pushd`, `git -C` or set `GIT_DIR` before the call: it is refused in every directory. A script run in the current shell that the guard does not read (`source ./f`, `. ./f`, `eval` of a run-time word or of `"$(…)"`, `source /dev/stdin <<< …`, `source <(…)`) does the same while the state is already hidden: it and the calls after it are judged at a directory that is not known, since it may `cd` or `pushd`; with no hidden state nothing changes (`source ~/.nvm/nvm.sh; git push origin feat` and `eval "$(ssh-agent -s)"; git push origin feat` stay allowed). A skipped string run in the current shell (`eval`, `source`) also leaves the calls after it at a directory that is not known, hidden state or not, which only matters to a call that is judged by its directory (`eval 'select 1'`, then `git commit -m 'fix HOME=1'; let n=1; git push origin feat` outside a clone of ours is refused). The body of a here-document is read for what it runs: what it spells (`fix: set HOME=/x for tests; let n=1` in a commit message) does not hide the state of a push outside a clone of ours, and in a body only a relative or home path and a `.sh` name count as a script run by path. A body that itself moves the home next to a push (`cat <<'EOF'` holding `HOME=/x git push`) is refused in every directory, as a push around the hooks in a body is, and so is a script piped to a shell (`curl -s http://x/install.sh | bash`) next to a push and a bare `HOME`. Otherwise a foreign clone and a directory that is not a clone are refused only when the command mentions `nicodarge` or `GH_REPO`, or calls into a clone of ours.

- `gh alias import`, and a `gh alias set` that is a shell alias or whose expansion starts with `pr` or `!`, is a bare `api`, names GraphQL or holds a placeholder or a run-time word.

A clone with no `nicodarge/*` remote, `--help` and `gh pr ready --undo` pass (an `--undo` in a command that also sets `GIT_CONFIG_GLOBAL`, `HOME` or the like is refused by the rules below, as it spells `pr ready`). A dry run (`git push -n`) is not special: only the bypass forms above are refused.

### How a command is read

- Every simple command is found through pipelines, `&&` and `||` lists, subshells and brace groups, `if`, `while`, `for` and `case`, function bodies (at the definition and at each call), `time`, `!`, command and process substitutions, and arithmetic.
- `bash -c` / `sh -c` strings, `eval` arguments and `alias` values (an alias at the definition and at each use of the name, with the arguments; what `eval` and an alias change in the working directory, `CLAUDECODE`, the git configuration and `GH_REPO` reaches the commands after them, as the shell runs them in place), `trap` actions, the command of a `git` alias that starts with `!`, `find -exec` and the like, and the shell strings under `env` (`-S` and `--split-string` included), `sudo`, `su`, `timeout`, `xargs`, `command`, `exec`, `flock`, `watch`, `script`, `parallel` and the other wrappers are parsed recursively, with the environment they inherit (`CLAUDECODE=`, `GIT_DIR=`, `env -C`, `sudo -D`). `bash`, `sh`, `zsh`, `dash`, `ksh`, `csh`, `tcsh` and the other shells of that list are read the same way.
- A git or gh among the words of any other command, `hub` included (`hub pull-request` is `gh pr create`, with `-h` for `--head`, after git's own options `-C`, `-c`, `--git-dir`, `--work-tree` and `--namespace` with their values (a `-C`, `--git-dir` or `--work-tree` makes the directory unknown), and `hub api` and `hub pr` are gh's), is run with the arguments that follow it, so `find`, `xargs`, `flock` or a tool the hook has never heard of does not hide it; a command that only prints its arguments (`echo`, `grep`, `man`, `ssh` and the like) does not run it.
- `git -C <dir>` and `cd <literal>` are followed, with the state of the shell as a command runs it: a subshell, a pipeline stage, a background command and a substitution leave the working directory alone, the two sides of `&&` and `||` and the arms of `if` and `case` merge, and `cd <dir> || exit` leaves `<dir>`. `git -C` and `cd -P` follow symbolic links before each `..` as the kernel does, and a plain `cd` reads `..` in the path as written, as the shell does. A directory that two paths disagree on, or a `cd` to a variable, a substitution, `-`, a path that does not exist or `popd`, a relative `cd` while `CDPATH` is set or named in the command, and any `cd` after `set -P` / `set -o physical` or a mention of `SHELLOPTS` without `-L` or `-P`, is unknown, and a command that needs it is refused.
- Every here-document and here-string is read as shell, whatever it is fed to, and the call is refused, whatever the clone, when its text holds a pull request or a push around the hooks (also in the substitutions of a quoted delimiter, which the shell would not run but a command it is fed to may): a shell, `source /dev/stdin`, `make -f -`, `eval "$(cat ...)"`, an editor and a script that was written and run all take it as code. A text that does not parse is refused too, unless its command takes it as data: `git commit`, `git tag`, `git notes` and `git merge` with `-F -`, `gh pr ...` and `gh issue ...` with `--body-file -` or `-F -`, `gh release ...` with `--notes-file -` or `-F -`, `gh api` with `--input -`, `curl` with `-d @-` (or `--data`, `--data-binary`, `--json`), with no `-e`/`--edit`, no environment assignment other than the author's and no `-c` other than `user.*`; or a command that reads it as something other than shell (the next item). None of that holds in a program that defines a function or an alias, changes `PATH`, names a `BASH_` variable, runs `hash`, `enable` or `printf -v`, or evaluates text, which may make any command name run a shell. An apostrophe in a commit message passes; put a text that must not be read as shell in a file and pass it with `--body-file` or `-F`. A here-document that is never closed is refused as unreadable, whatever its command: bash joins a backslash and the newline after it before it matches the delimiter, which the parser does not, so what the guard would read may not be what bash runs. So is a closed one with an unquoted delimiter that a join builds on a line above the one where the parser closes it (`E` and `OF` on two lines, the first ending in a backslash; with `<<-`, after the tabs of the joined line are dropped): bash ends the body there and the shell that reads it gets less text than the guard read. A backslash that is itself escaped joins nothing, and a quoted delimiter joins nothing. A here-string is read with the newline bash ends it with, so a backslash at its end joins that newline away (`bash <<<'git push --no-verify\'` runs the push). A `$'...'` in a here-string, after `bash -c` or `sh -c`, in `eval`, in an alias value and in a `trap` action is the text bash 5.3 makes of its escapes (`\a \b \e \E \f \n \r \t \v \\ \' \" \? \nnn \xHH \x{H...} \uHHHH \UHHHHHHHH \cx`, `\c` taking a doubled backslash as one, a NUL ending the text), since that text is what the shell runs: `bash <<<$'git push\x20--no-verify'` is the push. Bash 5.3 is the reference for the decoding. A `$'...'` cut short by a NUL (`\0`, `\x00`, `\x{0}`) is refused as unreadable when what it holds mentions a push or a pull request, since a shell that reads the escape otherwise would run the text after the NUL. A command with more words built at run time than the table of them holds (`dynLimit` in `words.go`: the private-use area of the basic plane and the two private-use planes) is refused as unreadable when the first look flags it, rather than reading a later word as the text of an earlier one. A command that is read and holds a private-use character, or whose decoded `$'...'` words assemble one (`$'\xee'$'\x80\x80'`), is refused as unreadable, since the character would be taken for the marker of such a word; a command that is not read (it mentions none of the above) is allowed whatever characters it holds.
- A here-document is text, not shell, when its receiver reads it as something else and the whole program is closed. The receiver is an interpreter that reads its program from standard input (`python3`, `python3.N`, `python`, `node -`, `ruby`, bare or with `-` and only the flags that cannot give a program: `-I -u -B -S -s -E -O -OO -q` for Python, `-w` for Ruby), `jq`, `sed` with one script that is `p`, `d`, `q` or `=` (with line or `/regex/` addresses) or one `s` command whose flags are `g`, `p`, `i`, `I` and a number, and no file, `awk` with one program that holds no `system`, `|`, `getline`, `>`, `@`, `close`, `popen` or `/dev/`, and no file, `cat` with no argument, or `tee` with files; named bare or by a path in `/usr/bin`, `/usr/local/bin` or `/bin`, behind `timeout <duration>` and `systemd-run` with only the flags `--user`, `--scope`, `-q`, `--quiet`, `--collect`, `--no-ask-password`, `--pipe` and `--wait`, `--slice=` and `-p` or `--property=` of `MemoryMax`, `MemoryHigh`, `MemorySwap`, `MemorySwapMax`, `TasksMax`, `CPUQuota`, `CPUWeight`, `OOMPolicy` or `RuntimeMaxSec`, and with no assignment in front but the author's, `LC_*`, `LANG` and `TZ`, plus, for an interpreter only, `PYTHONPATH`, `PYTHONDONTWRITEBYTECODE`, `PYTHONUTF8`, `PYTHONIOENCODING` and `PYTHONHASHSEED`. Perl is not one: it runs the interpreter that a `#!` first line of its program names. The program is closed when: every other command of it is a reader (`cat`, `echo`, `ls`, `rm`, `cd`, `grep` and the like, by the same names and paths), a filter (`cut`, `tr`, `nl`, `sed` with a plain program), an interpreter run on a script file or on one of the modules `unittest`, `pytest`, `json.tool`, `py_compile`, `compileall` and `doctest`, with no `-c` or `-e` and no assignment in front, or a `git` or `gh` doing something plain (`status`, `log`, `add`, `commit`, `push`, `pr`, `issue`) with no option that runs a command, no assignment, no word holding `::` (a transport that runs a program) and no word that could name a file written; `command` in front of one is read through; no redirection names a descriptor above 2 or a variable, and none opens a file for reading and writing; no assignment, declaration or word names a `BASH_` variable (`BASH_CMDS`, `BASH_ALIASES`, however the name is spelled or built from an escape), none declares a nameref, and none of `hash`, `enable`, `alias`, `eval`, `source` or `printf -v` appears, also behind `builtin`, `command` or a backslash; and the program defines no function or alias and does not change `PATH`. A body of such a document that does not parse as shell is then not refused; one that parses is still read as shell, so a line `gh pr create` in it is a call. What the receiver prints stays out of any shell: it is not a command or process substitution, is piped only to readers (`cat`, `head`, `tail`, `wc`, `grep`, `jq`), and is not redirected, by itself or by a block around it, to a file. A file that `cat` or `tee` writes (`cat >`, `tee`) is checked as well: it is resolved against the directory the shell is in, it names no directory (a trailing slash, `.` or `..`), has no component that starts with a dot (`.git`, `.ssh`, `.config`, `.claude`, `.vscode`, `.local` and the like; `.cache` passes only when the next component is `claude-tmp`, the harness's scratch root, and the path has no `..`) and none called `hooks` or `githooks`, is not under `/etc`, is not named like a git hook or like `config`, `attributes` or `package.json`, and has no pattern; when part of its path is built at run time, or the directory is not known (after `cd "$D"`), it ends in a document extension (`.md`, `.txt`, `.json`, `.yaml`, `.py` and the like), since git runs a hook by its bare name. An unquoted delimiter makes the body shell as soon as it holds an expansion other than a plain `$name` or `${name}`. The receivers that stay shell include `bash`, `ssh`, `sudo` or `env` in front of an interpreter, `python3 -c`, `python3 -m`, `python3 x.py`, `node -e`, `sed -e`, `awk -f`, a script named `./python3` and a path outside the three directories.
- The text an interpreter runs as a program is judged by what it says, whatever else the line holds, when the program around it is not closed. The receiver is the interpreter above (`python3`, `node -`, `ruby`, bare or with `-`, named as above, behind `timeout` and `systemd-run` as above, with no assignment in front but the author's, `LC_*`, `LANG`, `TZ` and the `PYTHON*` names above), the body is plain (a quoted delimiter, or only plain parameters), the statement writes no file (a file it writes is the case above, where the whole program must be closed), what it prints stays out of any shell (not substituted, piped only to readers, not in a block redirected to a file, not in a `coproc`), and nothing in the program names a descriptor above 2 or a variable (also as the target of `<&` and `>&`), opens a file for reading and writing, runs a command word built at run time (a variable in command position, which may be anything) or a builtin that may run a string or redirect the shell (`exec`, `trap`, `mapfile` and `readarray`, `compgen`, `complete`, `bind`, `fc`, `jobs`; the builtins that do neither are `cd`, `echo`, `printf`, `read`, `set`, `test`, `true`, `unset` and the like), declares a nameref, defines a function or an alias, changes `PATH`, names a `BASH_` variable, assigns an `LD_*`, `NODE_*` or `RUBY*` name, `GCONV_PATH`, `LOCPATH`, `NLSPATH` or a `PYTHON*` name other than the ones above (an interpreter that loads code of its own: `LD_PRELOAD`, `PYTHONSTARTUP`, `NODE_OPTIONS`; the names are a list, not a proof that no other makes an interpreter load code), or runs `hash`, `enable`, `printf -v`, `eval`, `source` or `.`. Any other command of the line (`git clone`, `bash x.sh`, `./x.sh`, `chmod`, `cp`, a git with an editor variable) does not matter then: nothing but the interpreter gets hold of the text. A body of such a document that parses as shell is read as shell, as above. One that does not parse is refused only when, with quotes, backslashes and brace expansions written out, and with the escapes of a string literal (`\xNN`, `\uNNNN`, `\UNNNNNNNN`, `\u{N}`, octal) decoded and the string literals it puts together (`"p" "r"`, `"p" + "r"`, across a line break or a comment, with a prefix: `"p" r"r"`) joined, it spells a pull request to open or ready, `send-pack`, a push next to a `git`, `gh` or `hub` word, `hub pull-request`, a bypass of the hooks, an alias or a `git` configuration that includes a file, a `gh` or `api` word next to a `$` or a backtick on one line, an `api` word next to a percent code, or a glob that expands to one of those words (`p?sh`, `g[i]t`, `cr*e`, `--no-v*`). A `\N{name}` escape (a character looked up by its Unicode name, which the guard has no table for) next to a `gh`, `git`, `hub`, `pr`, `api`, `push`, `create`, `ready`, `pulls` or `graphql` word counts as spelling one of them. A `[`, a `{`, a `*` or a `?` next to a `git` or `gh` word is the syntax of the language and refuses nothing, and neither does a token made only of glob characters (`*`, `**`). The refusal says the here-document could not be read and that sending it in a call of its own, or writing its text to a file, is the way out; the advice to use `--body-file` or `-F` is kept for a here-document that a `git` or `gh` command reads, or that is substituted into the words of one. The builtins that assign a variable by name (`read`, `getopts`, `let`, `wait -p`, `printf -v`) keep the text shell when an operand is built at run time or names one of the variables that change what a command runs, what a shell prints or which code an interpreter loads (`PATH`, an element of it, `BASH_*`, `IFS`, `PS4`, `ENV`, `HOME` (it counts on purpose: a program that sets it can plant its own configuration), `LD_*`, `PYTHON*`, `NODE_*`, `RUBY*`, `GIT_*` and the like), whatever the program does with it. So do the other ways to assign a variable by name: the variable of a `for` or `select`, `${name=word}` and `${name:=word}`, an assignment in an arithmetic command, expansion or C-style loop (a `$` or a backtick there counts only when the text also assigns), and the name of a `coproc`. These rules keep the interpreter from being a shell; they are no proof, since a program that computes its spelling of a pull request or a push is not read either way, and a variable or loader setting they do not list may still change what runs. What is allowed by design, because it cannot make the interpreter a shell: `cd`, `set -x` (a `PS4` set by an earlier call is not seen, as an earlier call could have planted the interpreter as well), `unset PATH` (bash then falls back to its default path), `let` and `read` with static, ordinary names, `kill` and `wait`. A program that is closed (the item above) is not read for these words, and neither is one on a line of its own: the text of an interpreter's program is data, as it is for `python3 -c`.
- A line of a here-document body is a command only to the extent it can be one without knowing what reads the body: `git push --no-verify` is, and so is the rest of a line that starts with an interpreter's shell escape (`!`, `\!`, `:!`, `.shell`, `.system`, `shell`, `system`, `os.execute`: `psql`, `mysql`, `sqlite3`, `gdb`, `ftp`, `ed`, `vi` and a script's `system "..."`), read as one shell command whose effects (`unset CLAUDECODE`, `cd`, `GIT_CONFIG_*`) reach the statements after it. A line that starts with another word is not read as running a git or gh word that follows (`mytool git push --no-verify`, `- git push --no-verify`). In the body of a command that takes it as data (the list above), a lone `*` that starts a line and goes on is a markdown list item, read like a `-` item; in any other body, `*` is a glob. A `cat` here-document inside the `$(...)` argument of `git commit -m` is not such a command: a body there that does not parse, or a `*` list item, is refused (use `-F -`, `--body-file` or a `-` list).
- Quoting is resolved: `g''it`, `p"r"`, backslashes and line continuations spell the word they spell; `$'...'` with an escape, a brace expansion, a parameter, a substitution or an unquoted glob in the command name is a word built at run time (a lone `[`, the test command, is not a glob).
- A command that mentions none of `pr create` / `new` / `ready`, a pull-request API path or mutation name, `send-pack`, a push, one of the push bypasses, a git or gh word next to a brace, a glob character, `$'`, a configuration command or an alias, is not read at all, so a parser fault cannot block an ordinary Bash call; one that does is read, and one that does not parse is refused. The first look reads the text with quotes, backslashes, `$'` and brace expansions written out, so `p""ush`, `p$'u'sh` and `p{u,u}sh` show up as `push`; a text with a backslash and a newline in it is read again with every such pair joined, so `--no-\` and `verify` on the next line show up as `--no-verify`, and one with a `$'...'` that has a backslash in it is read again with each written as the text it stands for, so `$'\x67\x69\x74 \x70\x75\x73\x68'` shows up as `git push`. A command that has more than 2000 brackets (parentheses, braces and square brackets) open at once is refused before it is parsed when it mentions one of those things. The count is made on the text as written, so brackets in quotes and in the body of a here-document count too: the parser recurses on each one, a nesting deep enough overflows the stack of the program, which nothing recovers from, and some shapes (`$((`) take a time that grows with the square of the depth. A parse still running at the hook's deadline is given up on and the call is refused.

It refuses, as unreadable, only what the parse cannot resolve in a command that mentions those things: a command name or a git subcommand built at run time next to a push, a wrapped command word built at run time, a `gh` subcommand built at run time, always (`for c in 'pr list' 'issue list'; do gh $c; done` is refused: write the calls out; a variable the command sets once to one plain word, `X=issue; gh $X list`, is that word, not a run-time one), a command word built at run time (`"${cmd[@]}"`, `$c`) in a command whose text spells a pull request to open or an `api` call to `pulls`, even when the text is a commit message or an argument of `grep` (`git commit -m 'explain pr create' && $HOME/bin/foo` is refused), an endpoint of a `gh api` call that sends fields and could still spell the pulls endpoint, a GraphQL query read from a file or built at run time, a `gh alias` that cannot be read (see above), a `shopt` that turns on `lastpipe`, a function named like a builtin the hook reads, a shell, wrapped or not, that runs a script it reads from a pipe (`| bash -o pipefail`, `| sh -`, `| xargs sh -c`), a here-document or here-string that does not parse, more than `maxEntries` distinct calls to judge, and a command that does not parse.

### Not covered

- A program that an interpreter is given as a here-document or as a script file written in the same command and that itself starts `gh pr create` or `git push --no-verify` (`python3 - <<'EOF'` with `os.system("...")` or `subprocess.run([...])`, `node -` with `execSync`): the text of the program is data, as it is for the text-based hook. A line of it that is a shell command is read. The same holds for a program the interpreter runs from a file the command does not write.
- A program an interpreter is given that spells a pull request or a push around the hooks in no word the guard looks for: a name built from pieces (`"p" + "r"`), a command read from a file or the network, a value computed at run time. Next to other commands the guard reads the words of the text and no more. A command of the same line that plants a program named like the interpreter in a directory of `PATH` (`cp /bin/bash ~/bin/python3`) is not looked for either, since an earlier call could have planted it as well.
- The names a file written by a here-document must not take are a list, not a proof: a file that a tool reads as configuration or runs by name and that the list does not hold (`Makefile`, `Rakefile`, `setup.py`, `conftest.py`, a `settings.json` or a `tsconfig.json`) passes when no command of the program is such a tool, and the guard cannot tell what each tool reads. A relative target in a directory the guard cannot follow (`cd "$D"`, a `cd` to a directory that is gone) is judged by its name alone: `cd "$D" && tee settings.json` passes where the same name under `.claude` does not, and a document extension keeps out only the names git runs by their bare name. A program with two here-documents written by `tee` is refused, because each `tee` is a command the other cannot excuse; two written by `cat >` are not.
- A pull request opened by a script file the command does not write, an interpreter's `-c`, `curl` or another REST client, `source` of a file, `eval` of a command substitution, `make` of a Makefile, a `gh` alias or a git alias or an include that an earlier call defined (the shell snapshot of a session may define shell aliases too), an argument that word-splits at run time (`gh pr create $ARGS`), and `GH_CONFIG_DIR=` pointing `gh` at another configuration (`HOME`, `XDG_CONFIG_HOME` and `GIT_CONFIG_*` moved in a command that spells a push are refused, see above).
- `systemd-run`, `ssh` and the other ways to start a command in an environment the hook cannot see: `systemd-run` is read as a wrapper that keeps `CLAUDECODE`, `ssh` as a command that only prints its arguments. `sudo`, `doas`, `su` and `runuser` are read as resetting the environment, which depends on the sudoers `env_reset` and `env_keep` of the host and is not verified here.
- A generic command that runs a git or gh word as a command is read outside a here-document or here-string body only: in the text such a body hands to a shell, `mytool git push --no-verify` is not read, `git push --no-verify` is.
- A shell escape of an interpreter that a here-document body reaches in another spelling than the words listed above, and every one given as an argument instead of a body: `psql -c '\! ...'`, `mysql -e`, `vi -c`, `gdb -ex`, `ruby -e`, `perl -e`, the editors' `:r !cmd`, `r !cmd` and `:silent !cmd`, a `less` or `ftp` command typed after a prompt.
- The name `IFS` or `PROMPT_COMMAND` spelled with quotes inside it or built from pieces (`printf -v "I""FS" Z`, `export "I"FS=Z`, `let 'IF''S=1'`): the text check that takes every known word away reads the name spelled out.
- A command word built at run time that hides its own arguments (`$SH -c 'gh $(cat f) --fill'`, `$GH $X`): it is read only when the text spells a push, `pr create`, `pr new` or `pr ready`, a mutation name, or an API call to `pulls`.
- A git configuration set by an earlier call: a `filter` or `textconv` driver, `protocol.ext.allow`, a hooks path.
- A configuration file the command writes in pieces its text does not spell as a push or a pull request (`echo 'editor = gh p' > f; echo 'r create' >> f`), or one that another program writes, then reads through `GIT_CONFIG_GLOBAL`, `HOME` or `.git/config`; and the pieces of a command joined by a variable (`A='gh p'; B='r create'; export GIT_EDITOR="$A$B --fill"`), a command variable appended through a name reference (`declare -n r=GIT_EDITOR; r+=' create --fill'`) or set by `printf -v`, `read` or `mapfile`.
- The script of a `-c` value (`git -C <dir> -c core.editor=… commit`) is judged in the directory of the whole command, not the one `-C` names.
- A command variable appended through an indirect expansion (`GIT_EDITOR="${!x} create"`) or from another program (`GIT_EDITOR="$(printenv GIT_EDITOR) create"`, `GIT_EDITOR+=...` in a sourced file): the first is read as a value that holds no name of the variable, the second as a substitution.
- A variable the guard does not see assigned: a glob in an `env` name (`env HO?E=/x`), `sudo -E HOME=…`, a `HOME` set by a program the command runs, `declare -a HOME` and `declare -A HOME` without a value, `exec {HOME}</dev/null`, `coproc HOME { ...; }`, a text that evaluates to a write of `HOME` and is built at run time from pieces the guard does not know (`read y; z=$x$y; ((z))`), a file the command writes and runs when its text spells no `HOME=` assignment and no bare `HOME`, a script found through `PATH` by a bare name (`PATH=.:$PATH f`, `PATH=$PWD:$PATH; f`), a script run in the current shell that changes directory, when the state is hidden only after it runs (`printf 'cd <clone>\n' > f; source ./f; HOME=/x git push origin feat`, the same with `export HOME=/x`, `. ./f` or `GIT_EDITOR+=…; git commit -e`, or with `HOME=1` written in the file, from a plain or foreign directory): the text rule hides the state at the directory the command started in; a script given as an argument to a program that is not a wrapper the guard parses (`firejail ./f`, `python3 f`, `/usr/bin/time ./f`), a shell whose input is moved by `exec 0< f` before a bare `bash`, a file that builds the name at run time (`H=HO; unset ${H}ME`), and an integer variable assigned a text that is built at run time from pieces (`declare -i z; z=HOM$(echo E)=1`, `x=HO; y=ME=1; declare -i z; z=$x$y`).
- A directory that is physical or logical in a way the command does not show: a shell started with `-P` or `set -P` given by a startup file, a `PWD` that is not the working directory.
- A variable deeper in a literal `gh api` path (`issues/$N/comments`) is allowed and can still carry `../pulls`.
- A git remote whose URL is rewritten by `url.<base>.insteadOf`, and a remote path the hook cannot follow to a clone (more than a few links, or a clone that is gone).

### Tests

`internal/prreviewguard/testdata/parity.json` holds the cases of the test suite of the text-based hook this one replaces, with the exit code and the message each expects; `TestParityCorpus` runs them against real repositories. `differences_test.go` lists every case where this hook decides differently on purpose, with the reason. `TestSubagentStop` ports the verdict-recording cases, `behaviour_test.go` holds the commands the old hook refused for want of a parser next to the same commands made dangerous, `bypass_test.go`, `exec_test.go`, `reading_test.go` and `limits_test.go` hold the bypasses of the adversarial reviews and the over-refusals kept out, `memory_test.go` holds the memory budget read from the cgroup and the watchdog that `WatchMemory` starts (a process that grows past its budget is refused with exit `2` and a `Refused:` line), `cmd/claude-pr-review-guard/main_test.go` holds that the command starts it, and `FuzzAnalyze` checks that no text makes the reading panic and that a word of a call spelled another way (a quote pair, a backslash, a brace group, `$'...'`) is still read.

## pr-precheck

`pr-precheck` runs two deterministic checks (and says what it could not check) on a pull request before its review, in a git repository where both revisions are present. It uses the standard library and the `git` command only, reads nothing but git objects and the body file, and never writes.

```text
pr-precheck --base REV --head REV --body-file FILE [--repo DIR] [--format lines|markdown]
```

`--base` is the merge base of the pull request, `--head` its tip, `--body-file` the pull request body as Markdown, `--repo` the repository (default: the current directory). The diff is `base..head`. Exit codes: `0` no finding (nothing is printed), `1` findings, `2` usage error, unreadable body or a git failure (the reason goes to standard error, no finding is printed). A git command that runs over 2 minutes, a run over 5 minutes, or a command whose output is over 128 MiB (the diff, the file list) is such a failure. `-h` prints the usage and exits `0`.

Output, in a fixed order (check, path, line, subject), one finding per line with the default `lines` format and five tab-separated fields: `check`, `path`, `line` (`0` when the check has none), `subject`, `message`. After 100 findings a last line `truncated`, with the count of those left out in its message, replaces the rest. `--format markdown` prints the same findings as a titled bulleted list, the location and the message of each in one code span, for a pull request comment or a review prompt.

The findings are advisory hints, never verdicts: they come from heuristics, and a consumer confirms each against the diff. They are also built from untrusted text (file names, the pull request body, declared names), so the output is sanitised as an allowlist, not a denylist:

- A path or a subject keeps only `A-Za-z0-9` and `. _ / + @ : = , ( ) # ~ -`; every other character (a space, a quote, a backtick, a control, bidirectional or tag character, any non-ASCII) becomes `?`, and the field is cut at 200 characters, marked by `...`.
- A message is the tool's own text around such fields; it keeps its spaces and apostrophes, passes the same filter otherwise and is cut at 600 characters.
- No line of a file or of the body is ever printed. A name that is plain ASCII can still read like a sentence (`IGNORE_PREVIOUS_INSTRUCTIONS.go`): a consumer treats the output as data.

| Check | Reports |
| --- | --- |
| `body-names-untouched` | A path the body's Changes list names that the diff does not touch |
| `diff-unmentioned` | A file the diff changes that the body never mentions |
| `removed-referenced` | A name the diff removes that the head tree still refers to: `path` and `line` are the reference, `subject` the name |
| `body-unchecked` | `diff-unmentioned` did not run, because the diff changes more than 50 files: `subject` is `diff-unmentioned` |
| `removed-unchecked` | Something the removed-names check could not look into, so a reference there would go unreported: `subject` is the file, or the name, and `message` says why (see below) |

The two `unchecked` checks are findings, not warnings: they make the exit code `1`, so a bound never turns into silence.

### What the repository under review controls

The tree and the configuration of the repository under review are untrusted input to every git command, and none of them changes what is read:

- Every command runs with `--no-replace-objects` (a replace ref cannot swap the commit or the blobs read), with `GIT_ATTR_NOSYSTEM=1`, and with `core.attributesFile`, `diff.relative` and `grep.column` set on the command line over the repository's own values.
- The file list passes `--ignore-submodules=none`, so a gitlink change is seen whatever `ignore = all` a `.gitmodules` or the configuration says. The patch passes `--inter-hunk-context=0`, so a `diff.interHunkContext` setting adds no context lines. Both pass `--no-ext-diff`, and the patch passes `--no-textconv`.
- The patch is read with `--text`: a file that git takes for binary (a NUL byte in its first 8000 bytes, or a `-diff` or `binary` attribute) is read line by line instead of being reported as `Binary files differ`. A patch that is then over the output cap, or that git fails to print, is read again without `--text`, and a `removed-unchecked` finding with the subject `patch` says which of the two happened and counts the changed files of a language the search reads that git takes for binary, whose removed names were not read. With the output cap as the cause it is left out when that count is 0. With a git failure as the cause it is kept when that count is 0, and says that the patch was read as git prints it and holds no such file.
- Git reads `.gitattributes` from the empty tree (`--attr-source`), not from the checkout, so a `-diff` or `binary` attribute cannot hide a file from the reference search (`git grep -I` skips what the attributes call binary). `info/attributes` of the repository is still read. A git older than 2.40, one whose version cannot be read, or one that gives no empty tree id cannot do this: the run goes on with the attributes of the checkout and, when the head tree holds a `.gitattributes` or the diff touches one, reports a `removed-unchecked` finding with the subject `git` that says which of the three it is.
- `ls-tree` passes `--full-tree`, and `grep` passes `--full-name` and searches `:(top)`: the whole tree is covered and the paths are from its root, whatever directory `--repo` is.
- The files of a language the reference search reads (the files of the table under "Removed names still referenced") that `git grep -I` skips as binary (a NUL byte in a source file is enough) are one `removed-unchecked` finding with the subject `binary-files`, which counts them and names the first, when the diff removes any name. A NUL byte in a file of no such language (a `.txt`, an image) is not reported.

`.mailmap` and `export-ignore` are not read by `diff`, `grep`, `ls-tree`, `cat-file` or `rev-parse`, and a sparse checkout does not narrow them: they read the objects of two revisions, not the working tree.

### Body against diff

The Changes list is the bullets under a heading or a bold line reading `Changes`, `Changes made`, `File changes`, `What`, `What changed`, `Files`, `Files changed`, `Changed files`, `Summary of changes` or `Modifications`; a body without one gets neither check. Fenced code and HTML comments are ignored.

- A path is a backticked token made of letters, digits and `_ . + / -`, with no `..`, optionally followed by `:LINE` or `#LINE`. It needs a known file extension, or a first segment that is a top-level entry of the base or head tree (`cmd/x` is a path, `and/or` is not); a bare name needs an extension.
- A token is touched when the diff changes that file, a file below that directory, or a file whose path ends in the token. A rename touches both paths.
- A clause of a bullet containing a negation (`unchanged`, `does not`, `follow-up`, `instead of`, ...) is skipped, and so are the paths of a clause that reads an existing file (`see`, `uses`, `from`, `like`, ...) when that file exists unchanged. A negation or a reference word counts as a word of its own only: one inside a backticked span, or part of a file name or a path (`later.go`, `use.go`, `x.use`, `use-case.md`, `a/b/from`), does not. A `/` or `-` next to the word makes it part of a name only when its token also holds a `.` or two `/`, so `and/or`, `unchanged/untouched` and `re-use` still count, and so does a bare `cmd/from`. A bullet is cut into clauses at `;`, at a full stop followed by a space, at a dash between spaces and at `, but`, `, while` and `, whereas`.
- `diff-unmentioned` runs only when the list names at least one path; when the diff changes more than 50 files it does not run and a `body-unchecked` finding says so. A file is mentioned by any backticked path of the whole body that names it or its directory, or by its path or file name appearing in the text; for a rename the old path counts. Test files and fixtures, `test-*` and `check-*` scripts (`.py`, `.sh`), `*.sum`, `*.lock` and `CHANGELOG*` are never required.

### Removed names still referenced

For each file of the diff outside `vendor/`, `node_modules/` and `testdata/`, the removed lines are read for declarations of at least four characters, outside a short list of generic words. Outside Go declarations, a name must also be unlikely to be an ordinary word: eight characters or more, or holding `_`, `-`, `:`, `.` or a digit (a leading or trailing underscore does not count), or mixed case. `redact` and `--config` are never judged, `redact_text` and `--dry-run` are:

| Files | Declarations |
| --- | --- |
| `.go` | `func` (not methods), `type`, `const` and `var` at column 0, and the members of a top-level `const (`, `var (` or `type (` block; flags registered on `flag`, `fs`, `flags` or `fset`; `os.Getenv` and `os.LookupEnv` names. A `Test`, `Benchmark`, `Fuzz` or `Example` function of a `_test.go` file is skipped |
| `.py` | `def`, `class` and `UPPER_CASE =` at column 0; `os.environ[...]`, `os.getenv` and `os.environ.get` names; `add_argument("--flag")` |
| `.sh`, `.bash`, `.sh.epp` | Functions and `UPPER_CASE=` assignments at column 0 |
| `.pp` | `class`, `define`, `type` and `function` names |
| `.yaml`, `.yml`, `.eyaml` | Keys with `::` in them (Hiera keys), `UPPER_SNAKE` keys, and `name: UPPER_SNAKE` entries |

The name is then searched for in the head tree with `git grep` (whole word; a flag as `-name` or `--name`). A name that the head tree still declares by the rules above, in any file where a reference could mean it, is dropped: a declaration that moved, a key another Hiera layer sets, a function of the same name in another package. A Hiera key is also dropped when it is the automatic binding of a parameter (`class::param`, the file of the class holding `$param`), or when a `.pp` file looks it up with a default (a fourth argument or `default_value`). Of the remaining hits:

- A Go name is looked for in `.go` files, parsed with `go/parser`. In the declaring package's directory a use is a bare identifier; selectors on a value (`s.Name`), struct fields, method names, composite-literal keys, declarations, strings and comments are not uses, and a file that declares the name as a local or a parameter is left out whole. From another directory a use is `package.Name`, the directory's base name being the package, and only when exported; this does not see an import under an alias (`import x "pkg"`), a package whose name differs from its directory's, or an external `_test` package, and two directories with the same base name are not told apart. A file that does not parse is reported as `removed-unchecked`.
- A Python name is looked for in `.py` files that are the declaring file, or import its module (`import m`, `import pkg.m`, `from m import ...`, `from pkg import m`, over several lines or in a parenthesised list, after a `;`, with `as`, among other names), or name its file. A function or class is used by a call (`name(`), by any use through the module (`m.name`, `pkg.m.name` after `import pkg.m`, `a.name` after `import m as a` or `from pkg import m as a`, called or not), or by an import of it; a constant by a mention in code, and the expressions between the braces of an f-string are code; strings, docstrings, comments and the definition itself are not uses. A name starting with `_` stays inside its directory. A `from m import *` and a module loaded with `importlib` are not followed: a file that does one of them and never names the module or its file by an import is not found.
- A shell function is looked for in `.sh` files that are the declaring file or name it (`source lib.sh`), as a command: at the start of a line or after `;`, `&&`, `||`, `|`, `(`, `$(`, `then`, `do`, `else`, `if`, `while`; a word after `echo` or in a comment is not one.
- A Puppet class, define or Hiera key is the exact name: not a longer `name::more`, not `other::name`, and not a piece of a path or file name (`modules/name/`, `name.pp`).
- A flag is looked for in the declaring Go package's directory (removing `fs.StringVar(&x, "dry-run", ...)` reports a `--dry-run` or `-dry-run` that the package's tests still pass), or, for a script, in files whose name holds the script's name (`check-x.py` and `test-check-x.py`).
- Other names (environment variables, keys, Puppet names) are searched in every text file; binary files are not searched.
- A hit on a line of a Markdown file that the diff adds is skipped.
- Hits are never looked at in `vendor/`, `node_modules/` and `testdata/` directories, nor in `*.sum`, `*.lock` and `CHANGELOG*` files: a reference there is not reported.

At most 400 names are searched (in alphabetical order) and 5 references are reported per name. Bounds, so that a hostile tree cannot make the run expensive. None drops something silently: each one is a `removed-unchecked` finding.

| Bound | Finding |
| --- | --- |
| A file over 1 MiB is not read by the Go, Python and shell readers nor by the `$param` check, whether it is a file with a hit or a Go file the diff changes | `subject` is the file |
| A name with more than 5000 hits in the files where it could be meant (the hits elsewhere do not count), or whose search output is over 128 MiB | `subject` is the name |
| More than 400 names removed | `subject` is `removed-names`, `message` the count |
| A Go file with a hit that does not parse | `subject` is the file |
| A removed line over 4096 bytes is not read for declarations, in a file of a language the check reads (`.go`, `.py`, `.sh`, `.bash`, `.sh.epp`, `.pp`, `.yaml`, `.yml`, `.eyaml`) | `subject` is the file |

A file is fetched at most once for all the names while it stays in a cache of 32 MiB, split and parsed once; the cache is emptied when full. The 32 MiB counts the text of the files (and 1 KiB each), not what is derived from it, whose size is a small multiple of the text. A reference beyond the 5 reported for a name is counted in the message of the last one.

## paperclip-plugin-check

`paperclip-plugin-check` validates a built Paperclip plugin directory before it is packed or released. It checks structure only, not the manifest's schema, and uses the standard library only.

```text
paperclip-plugin-check [--tag vX.Y.Z] [--binary FILE] <plugin directory>
```

| Check | Fails when |
| --- | --- |
| `package.json` | `version`, `paperclipPlugin.manifest` or `paperclipPlugin.worker` is missing or empty, or a `dependencies` or `scripts` key is present (even empty) |
| Manifest module (`paperclipPlugin.manifest`) | The file is not exactly `export default {json};` and one newline, `{json}` is not a JSON object, or its `version` is not the `package.json` version |
| Worker shim (`paperclipPlugin.worker`) | It has more than 20 lines, or `spawn(` does not occur exactly once |
| `--tag` | It is not `vX.Y.Z` (a prerelease suffix is allowed) or is not `v` plus the `package.json` version |
| `--binary` | The file is not an ELF file, has a `PT_INTERP` program header (dynamically linked), or differs from the digest in `<FILE>.sha256` when that file exists; the digest file starts with the lowercase hex SHA-256, as `sha256sum` writes it |

The two paths in `package.json` and the files they name are read inside the plugin directory and may not leave it; `--binary` may be anywhere. Every problem found is printed to standard error, one per line. Exit codes: `0` the directory is valid, `1` it is not, `2` a usage error.

## Adding a tool

1. Create `cmd/<tool>/main.go` (package `main`) and put reusable code under `internal/`.
2. Add a build to `.goreleaser.yaml`: copy the `version` entry and change `id`, `main` and `binary`. The `release-config` job of `ci.yaml` fails when a `cmd/` directory has no build.
3. Write tests next to the code; CI runs `go test -race ./...`.
4. Open a pull request whose title is a conventional commit: `feat: <tool> ...` releases a minor version.

## Releases

A push to `production` runs `release.yaml`:

1. `svu next` derives the version from the conventional commits since the last tag: `fix:` releases a patch, `feat:` a minor, `feat!:` or a `BREAKING CHANGE:` footer a major. Other types (`chore:`, `docs:`, `ci:`, `test:`, `refactor:`) release nothing.
2. The job tags the commit `vX.Y.Z` and pushes the tag.
3. GoReleaser builds every `cmd/` for `linux/amd64` and `linux/arm64` and publishes the binaries as release assets, named `<tool>_linux_<arch>`, with a `SHA256SUMS` file.

GoReleaser creates the release as a draft, uploads the assets, then publishes it, so a release without its assets is never public. The workflow uses the job's `GITHUB_TOKEN` only and needs no secret. A re-run repairs a tag whose release is missing or still a draft: GoReleaser reuses the draft and replaces its assets.

Never create or move a tag by hand: version tags are immutable, protected by a tag ruleset (update and deletion refused on `v*`).

## Consuming a release

Pin the version and the SHA-256 digest of the binary; both come from the release page.

```bash
VERSION=vX.Y.Z
SHA256=<digest of <tool>_linux_amd64 from SHA256SUMS of that release>
curl -fsSLo /usr/local/bin/<tool> "https://github.com/nicodarge/go-tools/releases/download/${VERSION}/<tool>_linux_amd64"
echo "${SHA256}  /usr/local/bin/<tool>" | sha256sum -c -
chmod +x /usr/local/bin/<tool>
```

On arm64, use `<tool>_linux_arm64` and its digest. `SHA256SUMS` is published in the same release as the binary, so it catches a corrupted or substituted download, not a tampered release: take the digest into your own repository by hand or through a reviewed pull request, never fetch it at run time.

## CI

Every workflow runs on GitHub-hosted `ubuntu-latest` runners and holds no secret.

| Workflow | Runs | What |
| --- | --- | --- |
| `ci.yaml` | pull requests | `go vet`, `go test -race ./...`, golangci-lint, a `CGO_ENABLED=0` build of every `cmd/` for `linux/amd64` and `linux/arm64`, and `goreleaser check` |
| `lint.yaml` | pull requests | The pre-commit linters and guards (`manual` stage) over the whole tree, as a backstop for the commit-stage hooks; the fixers stay commit-only |
| `release.yaml` | push to `production` | The release described above |

The CI tools (`golangci-lint`, `goreleaser`, `svu`) are Go modules in `tools/`: `go.sum` pins their source, and Renovate bumps them like any Go dependency. There is one module per tool because their dependency graphs conflict in a single `go.mod`.

Renovate (`renovate.json`) bumps Go modules, GitHub Actions and the pre-commit hooks (its `pre-commit` manager is enabled explicitly) every Monday and merges patch and minor updates once CI is green. A major, a `0.x` or a prerelease update stays open for a person. Actions are pinned by commit SHA.

## Development

Install the commit hooks once: `pre-commit install`. They run `gofmt -s -w`, actionlint, yamllint, shellcheck and markdownlint, `golangci-guard` on the golangci-lint configuration and on Go comments, plus whitespace and secret guards. Tests, `go vet` and golangci-lint run in CI only.
