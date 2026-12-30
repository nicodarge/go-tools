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

`cmd/version` prints the version of the release it was built from. `cmd/claude-git-shim` is not run under its own name: it is installed as two symlinks, `git` and `gh`.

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
- `--min-release-age AGE` moves the cutoff of the newest-version rule back by `AGE`, for a repository that sets a minimum release age (pnpm `minimumReleaseAge`, Renovate `minimumReleaseAge`) and so regenerates its lockfile without any version younger than that: the new version may then be the newest one published at least `AGE` before `TIME` (still plus the 300 seconds). Only that alternative moves: the newest version the base already holds is allowed, every other rule is unchanged, and a version younger than `AGE` that the base does not hold is refused even when it is the newest. `AGE` is a whole number of minutes (pnpm's unit) when bare digits, or a whole number of up to 7 digits with a unit, `m`, `h`, `d` or `w` or its name, abbreviated or spelled out, in singular or plural (`3 days`, `72h`, `1 week`, `90 mins`, `2 hrs`), case-insensitive, with at most one space before the unit; at most 3650 days, and anything else is refused. A `TIME` whose cutoff leaves the years 1 to 9999 is refused as `FAIL: internal error (OverflowError)`. Without the option the age is zero.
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

`rev` is a release tag. `golangci-config-guard` runs on every commit and checks the configuration in the repository root (`args: ["--require", "a,b,c"]` adds required linters; `args: [dir]` checks another directory). `go-no-suppression` runs on the Go files being committed. Both are declared for the `pre-commit` and `manual` stages, so a CI job running the `manual` stage re-runs them. The hooks use `language: golang`: pre-commit builds the binary from the tagged source, so a Go toolchain that satisfies `go.mod` must be available. Renovate keeps the root `go` directive at the latest Go release: with `GOTOOLCHAIN=local`, the installed Go must be at least that version.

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

## claude-git-shim

`claude-git-shim` stands in front of `git` and `gh` inside Claude Code's shell commands and judges each call at run time, with the real argv and environment: after aliases, quoting, `eval` and globs are resolved, the shim sees exactly what runs, and no command text is parsed to find it. It judges only the calls that reach it (see [what it does not cover](#what-the-shim-does-not-cover)).

It is one binary that dispatches on `basename(argv[0])` and replaces itself with `unix.Exec` of `golang.org/x/sys` (not `syscall.Exec`, which gosec flags as G204): `git` or `gh`, installed as two symlinks in a directory that the shell prefix of the Claude Code session puts first in `PATH`. Any other name is a usage error (exit `2`). A refusal prints `claude-git-shim: refused: <reason>` on standard error and exits `2`; everything else replaces the process (`execve`) with the real binary, same argv, same environment except what a rule below sets.

The real binary is the first of `/usr/bin/git`, `/bin/git` (`/usr/bin/gh`, `/bin/gh`) that is an executable and is not the shim itself, else the first `PATH` entry that holds one and is neither the directory the shim was started from nor a link to the shim (compared by file identity). `CLAUDE_GIT_SHIM_HOPS` counts the nested calls through the shim and the fourth is refused, so a mis-installed link cannot loop.

### Profiles

The shim runs one of two rule sets, chosen by `/etc/claude-git-shim/profile`, read once at start. Nothing else selects it: no environment variable, no flag, because the process under judgment controls its own environment. The file is plain text: the first line that is not blank and does not start with `#` is `workstation` or `sandbox`; after `sandbox`, one optional `hooks_path=<absolute path>` line (`hooks_path=` or no line at all means no `core.hooksPath`; `hooks_path=/dev/null`, which the agents' recipes pass with `-c core.hooksPath=/dev/null` so that no repository hook runs with the App token, means the effective `core.hooksPath` must be exactly `/dev/null`).

```text
sandbox
hooks_path=
```

| File | Profile |
| --- | --- |
| absent | `workstation` |
| `workstation` | `workstation`; a `hooks_path` line is an error |
| `sandbox`, with or without `hooks_path=<dir>` | `sandbox` |
| anything else, a second profile line, an unknown key, a relative or unclean `hooks_path`, an empty file | refused |

The shim refuses to start, with exit `2` and the reason, when the file exists and cannot be read, is larger than 4096 bytes, is not a regular file (a link is followed, and a link to nothing is refused), is not owned by root, or is writable by its group or by others. Only an absent file is the `workstation` profile.

Everything not listed here is the same in both profiles: `--no-verify` and its abbreviations, subcommand aliases, `GIT_EXEC_PATH`, `GIT_TEMPLATE_DIR` and `--exec-path=`, the `pr merge` flags, the body and attribution rules, the archived-repository sweeps, the `gh search` and `gh api search/issues` rule that an owner sweep leaves archived repositories out, the credential refusals and the `gh api` rules (a merge through the API, `merge` or `merge-async`, is held to `merge_method=squash` and a `sha` and refuses `bypass_rules` in both profiles, as `gh pr merge` is held to `--squash` and `--match-head-commit`).

| | `workstation` | `sandbox` (the Paperclip agents' image, `nicodarge/gro-sandbox`, `images/agent-runtime`) |
| --- | --- | --- |
| `core.hooksPath` of `git push` and `git commit` | the managed hooks directory (`/usr/local/share/git-hooks`) | exactly the `hooks_path` of the profile file (`/dev/null` for the agents' image, set system-wide in its `/etc/gitconfig`, so `-c core.hooksPath=/dev/null` is equal and passes, and any other value or none is refused); without a `hooks_path` line it must be unset; in both cases a `core.hooksPath` set by `-c`, `--config-env`, `GIT_CONFIG_*`, `HOME` or the repository is refused |
| `CLAUDECODE=1` handed to the real git on `push` | set, so the `pre-push` review gate arms | not set: the image has no such gate |
| `gh pr view`, `list`, `checks`, `diff`, `status` | refused, pointing at the REST equivalents | allowed |
| record read by `gh pr create` (and `gh pr ready` in `workstation`) | `<git common dir>/pr-review-verdict`, written by `pr-review-record`; the tip must be pushed | `<absolute git dir>/gro-review-verdict`, written by the `review_record` helper of the agents' recipes (`skills/gro-handoff/*-hand-off-fix.md` of `nicodarge/skill-ia`); the tip is not checked for being pushed |
| `gh pr ready` | needs a clean recorded verdict, like `gh pr create` | needs none, as `gh pr ready --undo` needs none in both profiles: an agent readies its draft in a later run, after a QA pass, that has no clone and no record, and readying runs the CI review job again, which stays the gate before the merge; the flags are still read, and a `markPullRequestReadyForReview` mutation through `gh api graphql` is still refused |

`--no-verify` and its abbreviations stay refused in `sandbox` although a disabled hooks path makes them harmless: one rule for both profiles. The `sandbox` record is read as the agents' own `reviewed_clean` reads it: `<branch> <sha> <verdict>` lines, the last line whose first field (blank-separated) is the branch must be exactly `<branch> <tip> clean`, so a fourth field, a trailing carriage return or a short hash is not clean. The push is not checked because the agents push through a helper that names the repository URL and so updates no remote-tracking branch, after the same record check. The record, like the workstation's, is a file the agent can write: it stops a forgotten review, not a forged one.

A change to a rule reaches the sandbox only through a new `go-tools` release of `claude-git-shim` and the bump of that release in the `nicodarge/gro-sandbox` image; it is never a configuration the agents can change.

### git

The global options before the subcommand (`-C`, `-c`, `--config-env`, `--git-dir`, `--work-tree`, `--namespace`, `--super-prefix`, `--attr-source`, `--shallow-file`, `--exec-path[=]`, `--bare`, `-p`/`-P`, the `--literal-pathspecs` family, in both `--opt=value` and `--opt value` forms) are read as git reads them; an option the shim does not know is refused, since it could hide the subcommand. An alias of the subcommand is expanded from the configuration git itself reads (`git config --get alias.<name>`, with the same options and environment) and the expansion is judged; a `!` alias (from the configuration or `-c alias.<name>=!...`) is refused when its text, read with a shell parser, names `git` or `gh` (a word, a path to one, a word inside a quoted command), runs a command word built at run time, hands such a word to `eval`, `sh`, `env`, `xargs` and the like, or cannot be parsed: git puts its own exec path, which holds the real `git`, first in the `PATH` of the shells it starts, so a `git` named there is not the shim. The shim looks up no alias for a built-in (`git --list-cmds=builtins`) or for a `git-<name>` program git finds in its exec path or in `PATH` (`git --list-cmds=main,others`). Git does the same except for its deprecated built-ins, whose alias it runs (see [what the shim does not cover](#what-the-shim-does-not-cover)). A subcommand that is none of these nor an alias is refused when `help.autocorrect` would run the command git guesses.

| Subcommands | Rule |
| --- | --- |
| `push`, `commit`, `merge`, `pull`, `am`, `rebase`, `cherry-pick` | Refuse `--no-verify`, every prefix of it (git accepts the unique ones and refuses the ambiguous ones; the shim reads all of them as `--no-verify`), and `-n` where it is `--no-verify` (`commit`, `am`; in `push` it is `--dry-run`, in `merge`, `pull` and `rebase` `--no-stat`, in `cherry-pick` `--no-commit`). The last of `--no-verify` and an exact `--verify` wins, as in git; the values of options and everything after `--` are not options |
| `push`, `commit` | The `core.hooksPath` that `git <same global options> config --get core.hooksPath` prints, with the same environment and working directory, must be the managed hooks directory compiled in (`/usr/local/share/git-hooks`; the `sandbox` profile compares it with its `hooks_path` instead), after `filepath.Clean` on both sides, so any other value, a husky or lefthook directory included, is refused. That one comparison covers `-c`, `--config-env`, `GIT_CONFIG_*`, `GIT_CONFIG_PARAMETERS`, `HOME`, `XDG_CONFIG_HOME` and a repository's own setting. `GIT_TEMPLATE_DIR` is refused; `GIT_EXEC_PATH` and `--exec-path=<dir>` are refused unless they name the directory `git --exec-path` prints with the variable unset (git exports `GIT_EXEC_PATH` to everything it starts, so a hook or a helper that calls `git` carries it) |
| `rebase` | `--exec`/`-x` (any abbreviation, any form) is judged as a shell text, like an alias |
| `bisect run`, `submodule foreach`, `filter-branch`, `difftool` | The command they run is refused when it names `git` or `gh` |
| `instaweb` | The value of `--httpd` or `-d` (any abbreviation of the long option, glued, apart or in a cluster such as `-ld`) is run as a command, and is refused when it names `git` or `gh` |
| `send-email` | The value of `--to-cmd`, `--cc-cmd`, `--header-cmd`, `--sendmail-cmd` and `--smtp-server` (with one or two dashes, in any letter case, glued or apart, or a name of at least two characters that starts one of them and is not `to` or `cc`, which are options of their own) is refused when it names `git` or `gh` |
| every subcommand | The commands git would start for this call are refused when they name `git` or `gh`: `GIT_EDITOR`, `GIT_SEQUENCE_EDITOR`, `GIT_PAGER`, `GIT_SSH_COMMAND`, `GIT_SSH`, `GIT_ASKPASS`, `SSH_ASKPASS`, `GIT_EXTERNAL_DIFF`, `GIT_PROXY_COMMAND`, `EDITOR`, `VISUAL`, `PAGER`, and the configuration `git config --get-regexp` reads for the call (`-c` included): `core.editor`, `core.pager`, `core.sshCommand`, `core.askPass`, `core.fsmonitor`, `core.gitProxy`, `core.alternateRefsCommand`, `sequence.editor`, `pager.*`, `credential.*helper`, `gpg.*program`, `gpg.ssh.defaultKeyCommand`, `diff.external`, `diff.*.command`, `*.textconv`, `filter.*.clean/smudge/process`, `merge.*.driver`, `trailer.*.cmd/command`, `tar.*.command`, `remote.*.uploadpack/receivepack`, `submodule.*.update`, `hook.*.command`, `difftool.*.cmd/path`, `mergetool.*.cmd/path`, `browser.*.cmd/path`, `man.*.cmd/path`, `guitool.*.cmd`, `instaweb.httpd`, `uploadpack.packObjectsHook`, `gc.recentObjectsHook`, `interactive.diffFilter`, `imap.tunnel`, `sendemail.smtpServer/toCmd/ccCmd/headerCmd/sendmailCmd` (also `sendemail.<identity>.…`); an empty subsection counts too (`[credential ""]` is the key `credential..helper`). The one exemption: a `credential.helper` or `credential.<url>.helper` whose value is exactly `!/usr/bin/gh auth git-credential` (or `!/bin/gh auth git-credential`, the compiled-in locations of the real `gh`), which is what `gh auth setup-git` writes; it only answers git's credential protocol and its absolute path is the real `gh`. The comparison is on the whole value, with no blank trimmed: `!gh auth git-credential`, a path that is not a compiled-in location of the real `gh` (`/usr/local/bin/gh`, `./gh`, `/usr/bin/../bin/gh`), the value without its `!`, an extra argument and anything after a shell metacharacter (`;`, `&&`, `\|\|`, `\|`, `$(...)`) stay refused, as does that value under any other key; an empty value (git's reset of the helper list) is skipped as always |
| `push` | `CLAUDECODE=1` is set in the environment of the real git, so the pre-push review gate (`git-pr-review-gate`) always arms (`workstation` only) |
| `send-pack`, `http-push` | Refused: they send refs without running any hook |
| `subtree push` | Held to the rules of `push` for the hooks directory, `GIT_TEMPLATE_DIR`, the exec path and `CLAUDECODE=1`: `git-subtree` is a script whose own `git push` is the real binary, so the call that starts it is the one judged. `push` is matched as the subcommand of `subtree`, the first argument that is neither an option nor an option's value |
| `for-each-repo` | Refused unless the command it runs is `maintenance`: it runs its arguments with the real `git`, which the shim cannot judge |

### gh

`gh` is read as cobra and pflag read it: the command words are found with the rule cobra applies before it knows a command's flags, and the flags of the commands the rules judge are read against a table of their real flags (`-h` is `--help` wherever the command has no `-h` of its own) (long, short, glued and clustered forms, `--flag=false` for the booleans). A flag that is not in the table is refused for those commands. A user alias of `gh` is expanded the way `gh` expands it (the arguments fill `$1`, `$2`... when the expansion has a `$`, and are appended otherwise) and the resulting command line is judged as if it had been typed, global flags such as `-R x` at its start included; an alias the shim cannot expand (a placeholder its arguments do not fill, an unclosed quote) is refused. `gh` does not expand an alias twice. A `!` alias runs a shell whose `gh` goes through the shim again.

| Command | Rule |
| --- | --- |
| `pr create`, `pr ready` | Allowed only when the branch tip proposed has a clean recorded verdict (`<git common dir>/pr-review-verdict`; the `sandbox` profile reads the record of its table above) and is pushed (`workstation`); the `sandbox` profile applies this to `pr create` only, `pr ready` needs no verdict there (see the profile table); the repository is `-R`/`--repo`, else `GH_REPO`, else the clone's remotes. A clone with no `nicodarge` remote that names no `nicodarge` repository is let through. In the `workstation` profile `pr ready <number\|url\|branch>` reads the head of that pull request with a REST call of the real `gh` (`gh api 'repos/{owner}/{repo}/pulls/<n>'` when the call names no repository, so that `gh` resolves the base repository as `pr ready` does, and refuses a base that is not a remote of the clone and a head in another repository than its base) and refuses when it cannot; `pr ready --undo` is let through in both profiles |
| `pr create`, `pr edit` | `--body`/`-b` is refused: the body comes from `--body-file`/`-F` (`-` reads standard input, which the shim cannot check, and is refused) |
| `pr create`, `pr edit`, `pr merge` | The title, subject, body and body file are refused when they carry an assistant attribution: a `Generated with [Claude Code]` footer, a `Co-Authored-By: Claude` trailer, `noreply@anthropic.com` or a line that starts with the robot emoji |
| `pr merge` | Needs `--squash` and `--match-head-commit <sha>`; `--merge` and `--rebase` are refused. `--admin` is allowed. `--disable-auto` is let through |
| `pr view`, `pr list`, `pr checks`, `pr diff`, `pr status` | Refused, pointing at the REST equivalents: the GraphQL quota is shared by every session (`workstation` only: the `sandbox` profile allows them, the agents' installation token has a quota of its own) |
| `search prs`, `search issues`, `api search/issues` | An owner or organization sweep (`--owner`, `user:`, `org:`) is refused unless it leaves archived repositories out (`--archived=false`, `archived:false`) |
| `auth token`, `auth status -t` | Refused, as hygiene (the credential would land in a transcript), not as containment: see below for what still prints one |
| `api` | The method is `-X`/`--method`, else `POST` when `-f`/`-F`/`--input` is given and `GET` otherwise, as gh decides it. `POST repos/<o>/<r>/pulls` is judged as `gh pr create` is, by the same verdict check (a query string is read twice, split at `&` only and split at `&` and `;`, and a parameter that either reading gives is judged: `?head=feat;x=1` names two heads, `?x=1;head=production` names one in one reading and none in the other, and both are refused; `api search/issues` judges the `q` of both readings the same way; the head is the `head` field or query value, `{branch}` is the current branch, no head names the current branch; a repository named by id, a head read from a file or from `--input`, a placeholder other than `{branch}` and several heads are refused once the call runs in a `nicodarge` clone). `PUT repos/<o>/<r>/pulls/<n>/merge` and its `merge-async` twin are allowed only with `merge_method=squash` and `sha=<hex>` (fields or an `--input` JSON file) and with no `bypass_rules` or `merge_action` field of any value (`merge_action=direct_merge` merges past a merge queue, and the shim does not know the other values), and their `commit_title` and `commit_message` are scanned for an assistant attribution. Any query string on a merge endpoint is refused, and so are `merge_method`, `sha`, `commit_title`, `commit_message`, `bypass_rules` and `merge_action` given as `-f`/`-F` next to `--input` (which `gh` sends as query parameters, the file being the body): the rule reads fields only. A name written with brackets around it (`[merge_method]`, `]sha`) counts as the parameter it names. A non-`GET` `graphql` request whose query (`-f`/`-F query=`, `-F query=@file`, an `--input` file, decoded from JSON when it is) names `createPullRequest`, `markPullRequestReadyForReview`, `mergePullRequest`, `enablePullRequestAutoMerge` or `enqueuePullRequest` is refused; a body read from standard input or from a file the shim cannot read is refused. `-H X-HTTP-Method-Override` is refused |

Every rule fails closed on arguments it cannot read: a flag the tables of a judged command do not list is refused, so a `git` or `gh` upgrade that adds a flag to a judged command needs a new release of the shim before agents can use that flag (a known cost), and a command no rule names passes straight through. In the `workstation` profile the shim makes one network call of its own: the bounded `gh api` read of a pull request's head for `pr ready <target>`; the `sandbox` profile makes none. The rest of the verdict logic reads local files and git, and the only other `gh` call is `gh alias list`. The verdict logic is the package `internal/reviewverdict`: the shim reads its own argv, environment and `gh` flags, and hands the package the repository, head and pull request the call names.

Every process the shim starts is bounded, and a process that passes its limit is killed and refused with a reason that says it timed out, never waited for and never let through:

| Call | Limit |
| --- | --- |
| `git` (configuration reads, alias expansion, the verdict check) | 5 s each |
| `gh alias list` | 5 s |
| `gh api` (the head of a readied pull request, `workstation` only) | 15 s |
| the whole verdict check of `pr create` / `pr ready` (`pr ready` in `workstation` only), all its calls together | 30 s; each call gets what is left of it when that is less than its own limit |

A finished process that leaves a descendant holding its output open is an error after one more second, so it is refused too.

### What the shim does not cover

These are not reached, or not judged, by the shim:

- a shell that git starts outside the entry points above: a hook, a credential helper or an editor that runs a script which calls `git`, the todo list of `rebase -i`, and any program an alias or an `--exec` command runs, whose own `git` is the real one (git puts its exec path first in the `PATH` of everything it starts);
- a program that starts its command with another `PATH` (`env -i`, `command -p`, `sudo`, a service manager, a terminal multiplexer whose server was started elsewhere);
- a command that names the real binary by absolute path (`/usr/bin/git push --no-verify`; the helpers of the agents' recipes call `/usr/bin/git` and `/usr/bin/gh` that way and keep their own checks), or a `PATH` reordered so that the shim is not first;
- anything that prints or uses a credential without `gh auth token`: `gh auth git-credential get`, `git credential fill`, a credential helper, a program that reads the token from the environment or from `~/.config/gh`;
- an alias that replaces a deprecated built-in (`whatchanged`, `pack-redundant`; `git --list-cmds=deprecated`): git runs the alias, the shim reads the call as the built-in;
- the pre-commit skip list: `SKIP=<hook> git commit` skips named hooks without `--no-verify`;
- another program that talks to GitHub's API or to git's transport directly (`curl`, a library, a transport helper such as `git remote-https` driven by hand);
- the hooks of `merge`, `pull`, `am`, `rebase`, `cherry-pick` and every subcommand besides `push` and `commit`: they are only read for `--no-verify`, not held to the managed hooks directory;
- `gh` extensions, and GraphQL searches written as GraphQL (`gh api graphql` with a `search(...)` query).

The keys and variables it reads as commands git runs are the ones listed above, not a claim of completeness: a key or variable a git release adds, or one this list lacks, runs a command the shim does not see (`web.browser` is deliberately not one, since git runs it only as a tool name or through `browser.<tool>.cmd`). It also refuses more than it has to: a spawn key (a configuration key or environment variable git runs as a command) whose value merely mentions git (a path such as `/usr/share/doc/git/…`, `$(git config …)`, `/home/git/…`) or holds glob characters refuses every git call in that repository, until the value is changed or removed.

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

## api-review

`api-review` reviews a pull request by calling the Anthropic Messages API directly, through the official Go SDK. It sends a system prompt and a user prompt, lets the model read a checkout with three read-only tools, and prints one JSON object shaped like the result of `claude -p --output-format json`, so a script that parses that result can read this one.

```text
api-review --prompt-file FILE --system-file FILE [--model ID] [--effort LEVEL] [--timeout DURATION] [--max-turns N] [--root DIR]
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `--prompt-file` | none, required | The user message |
| `--system-file` | none, required | The system prompt; a leading YAML front matter block (`---` to `---`) is dropped, so an agent definition can be passed as it is |
| `--model` | `defaultModel` of `internal/apireview/apireview.go` | The model; it must have a price in `internal/apireview/cost.go`, or the run is refused before any request |
| `--effort` | `high` | `output_config.effort`: `low`, `medium`, `high`, `xhigh` or `max` |
| `--timeout` | `20m` | A Go duration bounding the whole run |
| `--max-turns` | `60` | The most requests a run sends |
| `--root` | `.` | The directory the tools may read |

Flags may be written with one or two dashes, and `-h` prints the usage and exits `0`. Diagnostics (one line per request and per tool call) go to standard error; standard output holds the JSON object only.

### Credentials

The client is the SDK's zero-argument one and the tool adds nothing to it. The SDK takes the first credential source that is set: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, a profile named by `ANTHROPIC_PROFILE`, then workload identity federation from `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID` and `ANTHROPIC_IDENTITY_TOKEN_FILE` (or `ANTHROPIC_IDENTITY_TOKEN`), with `ANTHROPIC_WORKSPACE_ID` when the rule covers more than one workspace. With federation the SDK reads the identity token file at every token exchange, the first one and each later one, and caches the access token until shortly before it expires. `ANTHROPIC_BASE_URL` redirects the requests.

### The request

- Each turn is one streamed request that sets `thinking` to adaptive, `output_config.effort` from `--effort` and `max_tokens` to 64000, and sends the server-side `fallbacks: "default"` with its beta header, so a request a safety classifier declines is retried on the model Anthropic names for that category.
- The system prompt carries a cache breakpoint, which caches the tools too since they render before it, and a top-level automatic breakpoint follows the end of the conversation as it grows.
- The history is append-only: each reply goes back as received, thinking blocks included, apart from a reply discarded for `schema_enforcement_failed` (below). The one edit to a reply is the API's own rule after a fallback in the middle of it: the thinking and tool calls before the last `fallback` block are left out, and the calls there are not run.
- `tool_use` runs the tools and sends their results; `end_turn` ends the run and its text blocks are the result; `pause_turn` sends the reply back as it is; `schema_enforcement_failed` (a model's output never matched a strict tool schema) discards the reply, runs none of its tool calls and sends the same request again, at most twice in a row before the run ends as an error, and each discarded reply counts as a turn and is billed; `max_tokens`, `refusal` and any other stop reason end the run as an error, and a reply cut off at `max_tokens` never has its tool calls run.

### Tools

Each tool has a strict schema (`strict: true`, `additionalProperties: false`). A bad call, a refused path or a failed read comes back as a `tool_result` with `is_error: true`; it never stops the run. Nothing runs a command.

| Tool | Does | Caps |
| --- | --- | --- |
| `read` | A text file with numbered lines, from an optional line `offset`, for an optional `limit` | 2000 lines, 64 KiB and 2000 bytes a line; the result names the offset that continues |
| `grep` | A Go regular expression (RE2) over the files under `path`, optionally only those matching `glob`, as `path:line:text` | 200 matches, 64 KiB, 300 bytes a match, files over 2 MiB and binary files skipped |
| `glob` | The files whose path matches a glob (`*`, `?`, `**`, `[abc]`, `{a,b}`) under `path` | 500 paths |

A truncated result says so. A `glob` with no slash matches file names at any depth; one with a slash matches the path below `path`; when `path` is a file, only its file name is matched. Walks do not follow or list symbolic links, devices or FIFOs, and skip every `.git` directory. A path inside a `.git` directory, however it is reached (a `..` element, an absolute name, a symbolic link), is refused by all three tools.

Every path is resolved against `--root` with its symbolic links resolved (`filepath.EvalSymlinks`) and refused when the result is outside it, whether it got there by an absolute name, a `..` element or a link; the files are then opened through an `os.Root`, without blocking, and checked to be regular files, so a FIFO or a device is refused and a file swapped after the check cannot leave the root either. A path under the root as it was given, before its links were resolved, is accepted.

### Output

```json
{"type":"result","subtype":"success","is_error":false,"api_error_status":null,"result":"...","num_turns":3,"total_cost_usd":0.0412,"usage":{"input_tokens":1200,"output_tokens":3400,"cache_creation_input_tokens":15000,"cache_read_input_tokens":42000}}
```

| Field | Content |
| --- | --- |
| `result` | The text blocks of the last reply, concatenated; the error message when `is_error` is true |
| `subtype` | `success`, `error_max_turns` or `error_during_execution` |
| `is_error` | `true` for any failure, a usage error included |
| `api_error_status` | The HTTP status of a failed API call, `null` otherwise |
| `num_turns` | The requests sent |
| `usage` | The tokens of every request, added up |
| `total_cost_usd` | The price of that usage, each reply at the rate of the model that served it, and an estimate after a server-side fallback (see below) |

Exit codes: `0` success, `1` any error (the JSON is printed whenever it can be), `124` when `--timeout` expired, as `timeout` does.

`total_cost_usd` comes from the price table in `internal/apireview/cost.go`, the one place the rates live, with the five-minute cache write rate. `--model` with no entry is refused, never costed at zero. A reply served by a model with no entry (after a server-side fallback) is kept and costed at the rate of `--model`, with a warning on standard error. The usage of a reply is that of the attempt that produced it: the SDK exposes `usage.iterations`, one entry per attempt, but not which entries are billed, so an attempt a fallback declined is not counted, and a reply costed at the rate of `--model` can be over or under its real price: after a fallback, `total_cost_usd` is an estimate.

### How it is tested

No test calls the real API. A fake Messages API (`httptest`) serves streamed replies for the tool round trip, each stop reason, the fallback boundary, an API error and a timeout, and checks what the tool sends, down to the cache breakpoints and the tool schemas. The same fake plays the token endpoint for the federation test, which checks that the token file is read again on the second exchange. The confinement tests build symbolic links out of the root, `..` paths, absolute paths and a FIFO.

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

Renovate (`renovate.json`) bumps Go modules, the `go` directive of the root `go.mod`, GitHub Actions and the pre-commit hooks (its `pre-commit` manager is enabled explicitly) every Monday and merges patch and minor updates once CI is green. A major, a `0.x` or a prerelease update stays open for a person. Actions are pinned by commit SHA.

## Development

Install the commit hooks once: `pre-commit install`. They run `gofmt -s -w`, actionlint, yamllint, shellcheck and markdownlint, `golangci-guard` on the golangci-lint configuration and on Go comments, plus whitespace and secret guards. Tests, `go vet` and golangci-lint run in CI only.
