# aws-tunnel

SSM tunnels to private AWS services, starting with a SigV4-signing proxy to OpenSearch. Pure Go: no `aws` CLI,
no `session-manager-plugin`, no Docker, no `fzf`.

```sh
go build -o bin/aws-tunnel ./cmd
aws-tunnel opensearch           # pick domain, pick SSM instance, proxy on http://localhost:8080
aws-tunnel opensearch --open    # same, then open http://localhost:8080/_dashboards in the browser
aws-tunnel -r opensearch        # ignore cache, reload domains and instances from AWS
aws-tunnel -t i-0123456789abcdef0 opensearch --host vpc-x.eu-west-1.es.amazonaws.com
aws-tunnel rds                  # pick database + instance, print a psql/mysql command
aws-tunnel rds --iam --user app # also print an IAM auth token, refreshed every 10 minutes
aws-tunnel apigateway --sign    # pick private API stage, proxy on http://localhost:8080, SigV4-signed
aws-tunnel elasticache --iam --user app  # pick cache, print redis-cli command and IAM token
aws-tunnel mq                   # pick RabbitMQ broker instance; connect with broker credentials over plain amqp on localhost
aws-tunnel mq-console           # pick RabbitMQ broker instance, proxy its web console on http://localhost:8080 and open it
aws-tunnel eks                  # pick private cluster, then: export KUBECONFIG=<printed path>; kubectl get pods
aws-tunnel shell                # pick instance, interactive shell (replaces ssmw start)
aws-tunnel tunnel --local 18085 --remote 8085 --host service.example.com
                                # localhost:18085 -> host:8085 through the instance (replaces gossm/ssmw fwdrem)
```

## Install

The public Homebrew tap requires no GitHub token or SSH authentication:

```sh
brew tap MDS-BD/tools
brew install --cask mds-bd/tools/aws-tunnel
brew upgrade --cask mds-bd/tools/aws-tunnel
```

On Windows, download the amd64 release zip and install it from PowerShell (replace the example version with a release
version, without the leading `v`):

```powershell
$version = "0.1.0"
$installDir = Join-Path $env:LOCALAPPDATA "Programs\aws-tunnel"
$archive = Join-Path $env:TEMP "aws-tunnel_${version}_windows_amd64.zip"
Invoke-WebRequest "https://github.com/MDS-BD/aws-tunnel/releases/download/v$version/aws-tunnel_${version}_windows_amd64.zip" -OutFile $archive
New-Item -ItemType Directory -Force -Path $installDir | Out-Null
Expand-Archive -LiteralPath $archive -DestinationPath $installDir -Force
& (Join-Path $installDir "aws-tunnel.exe") --help
```

To add it to your user `PATH` from PowerShell, run `$userPath = [Environment]::GetEnvironmentVariable("Path", "User")` and then `[Environment]::SetEnvironmentVariable("Path", "$userPath;$installDir", "User")`; open a new PowerShell window to use `aws-tunnel` by name.

Global flags (`--region`, `--profile`, `-t`, `-r`, `--local`) apply to every subcommand; run `aws-tunnel <command> --help` for the rest.

Local ports are stable: each command starts from a known base port and takes the first free one after it when busy
(up to 100 ports later). `opensearch`, `apigateway`, `mq-console` and `tunnel` use 8080, `eks` 8443, `rds` 50505, `elasticache` 56379, and `mq` 5672 (5671 with `--tls-passthrough`; override with `AWS_TUNNEL_MQ_LOCAL_PORT`). Override the base with `--proxy-port` / `--local-base`, or pin an exact port with `--local`.

## Services

| Command | Lists | Auth |
| ------- | ----- | ---- |
| `opensearch` | `opensearch:ListDomainNames` + `DescribeDomains` | local proxy SigV4-signs every request |
| `apigateway` | `apigateway:GET` on `/restapis` and their stages, private APIs only | none, or `--sign` for `AWS_IAM` methods (`execute-api:Invoke`) |
| `eks` | `eks:ListClusters` + `DescribeCluster`, private-endpoint clusters only | local proxy adds the IAM bearer token; your identity needs an EKS access entry (or `aws-auth` mapping) |
| `elasticache` | `elasticache:DescribeReplicationGroups` + `DescribeServerlessCaches` | AUTH token / RBAC password, or `--iam` token (`elasticache:Connect`) |
| `mq` | `mq:ListBrokers` + `mq:DescribeBroker` (RabbitMQ brokers only) | Broker username/password; local plain AMQP, TLS to the broker terminated by aws-tunnel (or `--tls-passthrough`) |
| `mq-console` | `mq:ListBrokers` + `mq:DescribeBroker` (RabbitMQ brokers only) | Broker username/password in the console login page |
| `tunnel` | instance picker only; `--host` omitted reaches a port on the instance | none, plain TCP |
| `shell` | instance picker only | `ssm:StartSession` on the instance |
| `rds` | `rds:DescribeDBClusters` (writer + reader endpoints) + `DescribeDBInstances` (standalone) | database password, or `--iam` token (`rds-db:connect`) |

API Gateway: the proxy calls `https://<api-id>.execute-api.<region>.amazonaws.com/<stage>`, which resolves to the
`execute-api` VPC endpoint only when that endpoint has private DNS enabled. The API resource policy must also allow
the VPC endpoint.

EKS: the proxy verifies the API server against the cluster CA and injects the token, so the printed kubeconfig
points at `http://localhost:8443` with no credentials and no `aws eks get-token` exec plugin. In PowerShell, set
`$env:KUBECONFIG` to the printed path; in bash, use `export KUBECONFIG=<printed path>`. `exec`, `attach`,
`port-forward`, `logs -f` and watches work through it. The kubeconfig is deleted on exit.

ElastiCache: cluster-mode-enabled groups answer `MOVED`/`ASK` with node addresses the single tunnel does not forward,
so only single-slot commands without cluster redirects work (plain `redis-cli`, no `-c`). Serverless caches and
cluster-mode-disabled groups work fully. TLS is kept but not host-verified (`--tls --insecure --sni <host>`).

RDS TLS: the client connects to `localhost`, so certificate host verification fails. Use `sslmode=require` /
`--ssl-mode=REQUIRED` (encrypted, not verified), or map the RDS host to `127.0.0.1` in the hosts file (`/etc/hosts`
on macOS/Linux; `C:\Windows\System32\drivers\etc\hosts` on Windows, edited as Administrator) and verify against
the [RDS CA bundle](https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem) with `--local` set to the
database port.

Amazon MQ RabbitMQ: by default `mq` serves plain AMQP on loopback only and prints an `amqp://localhost:<port>` connection hint; aws-tunnel opens a TLS session to the broker for each connection, verifying the certificate against the broker's AWS hostname, so no SNI override or hosts-file entry is needed. Credentials cross loopback unencrypted between your client and aws-tunnel. Use the username and password configured for the broker; aws-tunnel never reads, prints, or changes broker credentials. With `--tls-passthrough`, `mq` instead forwards TLS AMQP traffic unchanged and prints an `amqps://localhost:<port>` hint. In that mode, since the broker certificate is issued for its AWS hostname rather than `localhost`, configure your AMQP client's TLS server-name/SNI override to that hostname. Alternatively map the selected broker hostname to `127.0.0.1` in the hosts file (`/etc/hosts` on macOS/Linux; `C:\Windows\System32\drivers\etc\hosts` on Windows, edited as Administrator) and pin `--local` to the remote AMQP port (usually 5671), then connect using the broker hostname. Console endpoints are not AMQP endpoints.

`mq-console` serves the broker's RabbitMQ management console on `http://localhost:<port>` (base 8080) and opens it in the browser (`--no-open` to skip). Requests keep the broker hostname for Host, SNI and certificate verification, so no hosts-file entry is needed; log in with the broker's username and password.


## How it works

1. Credentials come from the standard AWS chain (env, `--profile`, SSO...). `sts:GetCallerIdentity` gives the account ID.
2. Domains (`opensearch:ListDomainNames` + `DescribeDomains`) and SSM-online instances (`ssm:DescribeInstanceInformation`,
   names from `ec2:DescribeTags`) are cached
   per account + region in `$(os.UserCacheDir)/aws-tunnel/<account>-<region>.json`, refreshed after `--cache-ttl` (24h) or with `-r`.
3. Pickers rank entries by frecency: every pick adds 1 to a score that halves every 14 days, so often *and* recently
   used entries come first.
4. An SSM `AWS-StartPortForwardingSessionToRemoteHost` session is opened in-process
   ([ssm-session-client](https://github.com/alexbacchin/ssm-session-client), multiplexed for agents >= 3.0.196.0).
   The picker shows each instance's SSM agent version and flags agents older than 3.0.196.0, which serve one
   connection at a time: update them with the `AWS-UpdateSSMAgent` Run Command document.
5. A local reverse proxy signs every request (opensearch-go `signer/awsv2`) and dials the tunnel, keeping the real
   domain name for Host/SNI: TLS is verified and no signing-host override is needed.

## Test

```sh
go test ./... -cover
```

## Release

Push a `v*` tag: the `release` workflow runs GoReleaser, which builds darwin/linux × amd64/arm64 and Windows/amd64
(Windows release archives are `.zip`; Windows/arm64 is not built), publishes the GitHub release and pushes the cask
to [MDS-BD/homebrew-tools](https://github.com/MDS-BD/homebrew-tools).

Release builds use the Go version selected from `go.mod`; the audited Go 1.27.3 compiler/runtime license and vendored package notices in `LICENSES/_go/1.27.3/` describe the toolchain snapshot used for that audit, not a compiler version enforced for future releases. Dependency resolution is read-only and pinned by `go.mod`/`go.sum`. Every release archive contains this project's MIT license, `THIRD-PARTY-NOTICES`, and the complete audited `LICENSES/_third-party/` and Go license bundle in `LICENSES/_go/`, including the unmodified HashiCorp `go-version` v1.9.0 source and MPL-2.0 license. See those files for dependency inventory, attribution and source availability. When changing dependencies, Go toolchain or release targets, rerun and review the cross-target license inventory and update bundled texts before releasing. See [PUBLISHING.md](https://github.com/MDS-BD/homebrew-tools/blob/main/PUBLISHING.md#rerunning-the-license-audit) for the license-audit procedure.

```sh
git tag v0.1.0 && git push origin v0.1.0
```

Repository secrets:

| Secret | Required | Content |
| ------ | -------- | ------- |
| `HOMEBREW_RELEASER_APP_ID` | yes | App ID or Client ID of the releaser GitHub App, see below |
| `HOMEBREW_RELEASER_APP_PRIVATE_KEY` | yes | Private key (`.pem`) of that app |
| `MACOS_SIGN_P12` | no | base64 of the *Developer ID Application* certificate exported as `.p12` |
| `MACOS_SIGN_PASSWORD` | no | password of the `.p12`; omit it when the file has none |
| `MACOS_NOTARY_KEY` | no | base64 of the App Store Connect API key (`.p8`) |
| `MACOS_NOTARY_KEY_ID` | no | ID of that key |
| `MACOS_NOTARY_ISSUER_ID` | no | issuer UUID of that key |

The tap is pushed with a GitHub App instead of a personal token: tokens last one hour and can only write to
`MDS-BD/homebrew-tools`. One-time setup (org admin):

1. Organization settings → Developer settings → GitHub Apps → *New GitHub App*. Any name and homepage URL; untick
   *Webhook → Active*; *Repository permissions → Contents: Read and write*; *Only on this account*.
2. On the app page, copy the **App ID** (or the Client ID, both work), then *Generate a private key* (downloads a
   `.pem`).
3. *Install App* → MDS-BD → *Only select repositories* → `homebrew-tools`.
4. Store both in this repo:
   ```sh
   gh secret set HOMEBREW_RELEASER_APP_ID -R MDS-BD/aws-tunnel --body <app-id>
   gh secret set HOMEBREW_RELEASER_APP_PRIVATE_KEY -R MDS-BD/aws-tunnel < ./app-name.private-key.pem
   ```
   then delete the local `.pem`.

Without the `MACOS_*` secrets the darwin binaries ship unsigned; the cask strips the quarantine flag on install.

Local dry run (GoReleaser 2.19 or later, required for the Homebrew cask's `install_steps` hook): `goreleaser release --snapshot --clean --skip=publish`.
