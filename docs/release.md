# Releasing Octays

Set the same version in `viva.toml` and `internal/buildinfo/buildinfo.go`.
Commit the source, including the Viva fork under `third_party/github.com/vivaui/viva`.
Add `docs/releases/<version>.md` to supply the release notes, or let GitHub
generate them. From the commit to release, push its version tag.

```sh
tag="v$(awk -F'"' '/^const Version = / {print $2}' internal/buildinfo/buildinfo.go)"
git tag "$tag"
git push origin "refs/tags/$tag"
```

The **Release** workflow creates a draft, builds macOS, Linux and Windows for
arm64 and amd64, verifies the complete set of 16 package files, and publishes
the draft with `SHA256SUMS`. The workflow uses the repository's `GITHUB_TOKEN`
with `contents: write`. Re-run failed jobs against the same draft. A job that
no hosted runner took is started again by the **Retry release** workflow, up to
five attempts in all; a job that ran and failed stays red. You can also run
`gh workflow run release.yml --ref "$tag"` for an existing, unpublished tag.

Windows packages are unsigned until VSign is configured in the
`release-signing` environment. Set
`OCTAYS_UPDATE_SIGNING_KEY` to add verified updater signatures. A configured
Cloudflare update mirror requires the signing key and both Cloudflare secrets.
Platform signing and notarization use the credentials described below.

The application is built from a clean local clone with a real `.git` directory.
Go 1.26 does not automatically stamp Git metadata from the `.git` file of a
linked worktree. Before each generated executable is packaged, `tools/checkbuild`
reads its Go build information and checks the exact commit, commit time, clean
source status and target OS/architecture; for Linux and Windows it also refuses
an executable built with cgo, so a package cannot silently take the build
machine's C library. Viva packages that checked executable
through `--program`, so the Windows executable is Authenticode-signed with the
configured options before the check reads it: Viva uses a supplied program as it
is and would otherwise package it unsigned. The check also works for
cross-compiled Windows binaries.
The optional `--installer` input is an externally built installer and is not
covered by this executable check; the automated release workflow does not use it.

Linux and Windows programs are built without cgo: Viva reaches those systems
through purego and their own system calls, so `viva build` pins `CGO_ENABLED=0`
for both targets. The Linux packages therefore do not link the C library of the
runner that built them (a cgo build would take that runner's glibc, and an
Ubuntu 24.04 binary refuses to start on a distribution with glibc 2.28). They
need only the libraries they load at run time: Vulkan, XCB and Cairo.

## What each job does

| Job | Runs on | Does |
| --- | --- | --- |
| Release draft ready | Ubuntu | Validates the tag and both version files, then creates or reuses the draft |
| macOS | macOS 15 | Creates disk images and ZIP archives |
| Linux | Ubuntu | Creates tarballs, Debian packages, PKGBUILDs and SRCINFO files |
| Windows | Windows Server 2022 | Builds NSIS installers and portable ZIP archives. With VSign enabled, verifies the Authenticode signer on each installer and executable. |
| Checksums | Ubuntu | Checks all package names and hashes and verifies configured updater signatures |
| Publish | Ubuntu | Publishes the verified draft and updates configured mirrors |

## The Viva update feed

Downloads use GitHub Releases by default. To publish an optional R2 mirror, set the repository variable `OCTAYS_MIRROR_URL` to its public HTTPS origin and configure the Cloudflare secrets. The mirror can publish two feeds:

- `$OCTAYS_MIRROR_URL/latest.json`, the existing one read by installed
  versions, with a minisign signature per package;
- `$OCTAYS_MIRROR_URL/viva/latest.json`, the signed Ed25519 feed
  `github.com/vivaui/viva/update` reads, with a patch per asset for the previous
  release (macOS zip, Linux tar.gz, Windows portable zip).

`tools/mirror-release.sh --announce` writes the second one when
`OCTAYS_VIVA_UPDATE_KEY` is set. The key is the base64 64-byte Ed25519 private
key (`viva update-keygen`); its public half is `VivaPublicKey` in
`internal/update`. The private key lives only in CI secrets and the owner's
offline copy. Without the secret only the existing feed is written, which is
what old versions read.

The Viva feed names the release's own assets and patches at
`releases/<tag>/`, so a patch URL is immutable. Patches are made from the
previous published release's matching archives; a first release, or a failed
download, simply has none and clients download the full archive. The Windows
portable zip's `octays-data` folder is excluded from its patch, because it is
the user's data.

Both feeds are published for 12 months after the first version that reads the
Viva feed ships; then the existing one and `tools/updatesign` are retired. The
migration stages and decisions are in
`.private/decisions/0021-updates-converge-on-viva.md`.

## What the gate checks

A failed build or checksum check leaves the draft unpublished. The release
script verifies that every expected package is present, the checksum manifest
covers each file, and configured update signatures match the built-in public
key. Published releases require a new tag for corrections.

To check a downloaded directory, run
`tools/release.sh --check-dir DIR --version VERSION`. For a GitHub release
without updater signatures, add `--allow-unsigned`.

## The release notes

The workflow uses `docs/releases/<version>.md` when present and appends the
vendored framework information to the draft. The website reads the Chinese
headings `## 新功能`, `## 改进` and `## 修复` from the committed notes.

## The framework commit

Every build uses the copy of Viva in the tagged commit under
`third_party/github.com/vivaui/viva`.

The macOS runner's architecture does not decide the output architecture: the
release script builds both arm64 and amd64, and Viva cross-builds the cgo/Metal
bridge for the other one. The deployment target is the `[mac] min_system` in
`viva.toml` (default 12.0), not the runner's macOS version. `viva` has a test that
builds a cgo program for the other Mac architecture and checks its Mach-O slice.

## Secrets

To enable Windows signing, configure VSign under **Settings → Environments →
release-signing**. Once enabled, a signing or verification failure keeps the
release in draft.

**Update signing**

| Secret | What |
| --- | --- |
| `OCTAYS_UPDATE_SIGNING_KEY` | the contents of the file `tools/updatesign generate` writes (for example `~/.octays/updater-signing.key`), a minisign private key. The matching public key is compiled into `internal/updatesign` |

Keep the private key in a password manager or on an offline medium as well as in
the secret. It is the trust root for every 0.1.2-or-later installation: if it is
lost, those installations can no longer update in place. Rotating it is a
migration — the release that carries the new public key has to be signed with the
old key — not a quiet secret replacement. The decision is
0001 (`.private/decisions/0001-updater-signing.md`, not in the repository).

**macOS**

| Secret | What |
| --- | --- |
| `APPLE_CERTIFICATE` | the *Developer ID Application* certificate **with its private key**, exported from Keychain Access as a `.p12`, then `base64 -i certificate.p12` |
| `APPLE_CERTIFICATE_PASSWORD` | the password you gave the `.p12` when exporting |
| `APPLE_ID`, `APPLE_PASSWORD`, `APPLE_TEAM_ID` | your Apple ID, an app-specific password for it (account.apple.com > Sign-In and Security) and the team ID (the `(TEAMID)` in the identity's name) |
| `APPLE_API_KEY_P8`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER` | instead of the three above: an App Store Connect API key (the contents of the `.p8`, its key ID and the issuer ID). Easier to revoke on its own |

The certificate is imported into a keychain created for the job and deleted with
it; no other keychain is touched. A certificate without notarization credentials
fails the job rather than shipping an image Gatekeeper would block.

**Windows**

| Secret | What |
| --- | --- |
| `WINDOWS_CERTIFICATE`, `WINDOWS_CERTIFICATE_PASSWORD` | a code signing certificate as a `.pfx` (`base64 -i code-signing.pfx`) and its password |
| `WINDOWS_SIGN_COMMAND` | instead: a command that signs `{file}` in place, for a key that lives in a token or a service such as Azure Trusted Signing. It runs on the Ubuntu runner, which has no `signtool`, so it must be something that runs there |

The Windows job runs on a Windows runner, so a signing service whose client only
runs on Windows can be used. TrustAsia VSign is wired in through the
`release-signing` environment (`tools/vsign/`). The workflow passes only these
settings to the Windows job, not `WINDOWS_CERTIFICATE` or `WINDOWS_SIGN_COMMAND`
(Viva refuses a certificate and a sign command together); those two remain for
a local `tools/release.sh` run.

| Setting | What |
| --- | --- |
| variable `VSIGN_SERVER` | Set to the signing service URL (`https://vsign.trustasia.com`) to enable Windows signing. Leave unset to build unsigned packages. |
| variables `VSIGN_CERT_HASH`, `VSIGN_OPERATOR_NAME`, `VSIGN_OPERATOR_SHA1` | the SHA1 of the certificate in the order, the operator's name, and the SHA1 of the operator's own certificate (the two hashes are different values) |
| variables `VSIGN_TOOL_URL`, `VSIGN_TOOL_SHA256` | an HTTPS address that serves the vendor's `ssigncode.exe`, and its SHA256; the file is refused if the hash differs |
| secrets `VSIGN_OPERATOR_PFX_B64`, `VSIGN_OPERATOR_PWD`, `VSIGN_KEY_PIN` | the operator's `.pfx` as base64, its password, and the key PIN set in the order |

The Windows job lives in `.github/workflows/windows-package.yml`, which the release
and the manually started *Windows package check* both run. The check builds and
signs the installers and zips, verifies their signatures, keeps the packages for a
day, and publishes nothing: run it before tagging a release that touches the
Windows build or the signing.

Create the operator in the certificate order; one order can serve several
repositories, but give each its own operator so its signing log and revocation
stay separate. An operator certificate expires (a year), and the secret must be
replaced before then. With `VSIGN_SERVER` set, a missing setting stops the
build rather than shipping an unsigned package. Each signed file is checked to
be valid and to carry the order's certificate before it replaces the original.

Current certificates mostly keep the key where a file cannot reach it; check what
your certificate authority issues before buying one. Packages are timestamped by
DigiCert's server unless `WINDOWS_TIMESTAMP_URL` says otherwise.

**CNB mirror**

| Secret | What |
| --- | --- |
| `CNB_TOKEN` | a CNB access token with write access to `dbxio.com/octays`, used by the code and release mirrors |

Optional: a release without it skips the CNB copy with a notice. The code mirror
and the repair workflow fail instead, because they exist only to mirror.

## Building by hand

```sh
tools/release.sh                       # everything this machine can build, in build/release-<version>
tools/release.sh --platforms linux,windows --out /tmp/out
APPLE_SIGNING_IDENTITY="Developer ID Application: Name (TEAMID)" \
APPLE_NOTARY_PROFILE=octays tools/release.sh --platforms mac
```

A by-hand run only ever leaves a draft. Sign and verify it with
`tools/release.sh --sums v<version> --expect-viva <sha>` when every platform is
uploaded, and check a release at any time — including one that shipped — with
`tools/release.sh --verify v<version> --expect-viva <sha>`.

On a Mac that is signed in to a keychain with the certificate, `APPLE_SIGNING_IDENTITY`
and a profile made once with `xcrun notarytool store-credentials octays` are enough;
no `.p12` is needed. See `viva help package` for every variable.

## The changelog page

The website's `/en/changelog` and `/zh/changelog` are built from
`docs/releases/<version>.md`: no release writes the page separately, and there
is no second copy to fall out of step. `website.yml` watches `docs/releases/**`,
so the release commit itself rebuilds the page. `website/lib/releases.ts` parses the
`## 新功能`, `## 改进` and `## 修复` sections at build time and takes each
release's date from GitHub, falling back to the notes' commit date when the
build has no network.

`docs/releases/<version>.en.md` is optional. It carries the same three sections
in English and is used for the English page; without it that page shows the
Chinese notes. Write it in the release commit when the English changelog should
read as English — there is no post-release website commit either way.

The release title carries the tag as-is (`Octays v0.1.2`, not `Octays 0.1.2`), so
the version on GitHub reads the same as in the app and in the changelog.

## The Cloudflare mirror

The *Publish* job is what puts a release on the `octays` R2 bucket on Cloudflare,
in three steps: `--copy` uploads every asset while the release is still a draft,
then the draft is published, then `--announce` writes `latest.json`. Splitting it
that way is what keeps the public release page, the website's download links and
the update feed from ever pointing at a file the mirror does not hold yet, and it
keeps the feed — the one thing installed copies act on — as the last thing that
changes. `--announce` also refuses unless the copied bytes are on the mirror: the
versioned URL has to answer with the size the file has locally.

The bucket answers on `$OCTAYS_MIRROR_URL`; the GitHub release stays the source
of record and the copy is only a faster path to the same bytes. `.github/workflows/mirror.yml`
is the repair path, not the trigger: *Actions → Mirror release → Run workflow*
with the tag does the copy and the announce again for a release that is already
public.

`tools/mirror-release.sh TAG` does the work and can be run locally:

```sh
tools/mirror-release.sh v0.1.2                          # copy and announce (repair)
tools/mirror-release.sh v0.1.2 --copy                   # copy only, feed untouched
tools/mirror-release.sh v0.1.2 --announce               # feed only, refuses a missing copy
tools/mirror-release.sh v0.1.2 --dir build/release-0.1.2   # work on what is already there
```

Object layout:

| Key | Cache | What |
| --- | --- | --- |
| `latest.json` | five minutes | version, tag, and every file's name, size and SHA-256; the only file at the bucket root besides `robots.txt` |
| `releases/<tag>/<asset>` | a year, immutable | the exact release asset |
| `releases/latest/<stable>` | five minutes | the same bytes, version out of the name (`octays-0.1.2-darwin-arm64.dmg` → `octays-darwin-arm64.dmg`) |

Everything a release is made of lives under `releases/`; the root only carries
the feed and `robots.txt`. `releases/latest` is not a tag: it is the projection
of `latest.json`, and the uploader deletes the alias of a name the new release no
longer ships, so an old format cannot keep serving stale bytes.

The website lists the packages attached to the latest GitHub release. The uploader
runs `sha256sum -c SHA256SUMS` first and refuses to mirror a release whose files
do not match it; `--announce` in turn refuses while any package is missing from
the bucket, so the feed cannot name bytes that were never uploaded.

The mirror steps need `CLOUDFLARE_API_TOKEN` with *Workers R2 Storage: Edit* (the
Pages token from docs/website.md covers the site only) and `CLOUDFLARE_ACCOUNT_ID`
(the same value the website workflow uses).

## The CNB mirror

`https://cnb.cool/dbxio.com/octays` is a copy of this repository for readers in
mainland China. GitHub stays the source of record; the copy only makes the code
reachable from a faster link. `.github/workflows/sync-cnb.yml` force-pushes every
branch and tag on each push to `main`, on a tag or a deleted ref, and on a
three-times-daily schedule that repairs a missed run. A branch or tag deleted on
GitHub is deleted on the mirror too.

`https://atomgit.com/t8y2/octays` is the same kind of copy of the code only,
kept by `.github/workflows/sync-atomgit.yml` on the same triggers. It needs the
`ATOMGIT_TOKEN` secret and does not carry release packages.

The CNB host also mirrors release packages: the *Copy the release to CNB* job runs
after *Publish*, and `tools/sync-cnb-release.mjs` copies the GitHub release's
metadata and every asset to CNB Releases, skipping files that are already there.
An asset is then downloadable at
`https://cnb.cool/dbxio.com/octays/-/releases/download/<tag>/<asset>`. The job also
attaches the signed Viva feed as `latest.json` and `latest.json.sig`, marks the
release as CNB's latest, and that alias is what the app's CNB update source
reads. The *Mirror release to CNB* workflow is the repair path: run it with the
tag to finish a copy that failed or to add a release that predates the mirror.
It only uploads what CNB does not already hold, and only attaches the feed when
the tag is the one the feed announces.

Both workflows need `CNB_TOKEN` as a repository secret: a CNB access token with
write access to `dbxio.com/octays`. The release job reports a missing token as a
notice and skips the copy so a release does not depend on the mirror being set
up; the repair workflow fails instead, because nothing was mirrored. `CNB_TOKEN`
is not needed by the app or the R2 mirror. Without the token the code workflow
stops with an error rather than syncing nothing. The destinations are fixed in
the workflows, and the jobs refuse to run from a fork.

## In-app updates

Manual, startup and tray checks read the latest published stable release from
`https://api.github.com/repos/octays/octays/releases/latest`. The update dialog
shows its release notes and links to its GitHub release page. A release with a
matching platform asset, SHA-256 digest and updater signature supports in-place
installation. Download-only releases open the GitHub page for manual installation.

Selecting CNB changes the package download when its signed feed matches the
GitHub release version, size and digest. If that copy is missing or stale, the
app keeps the GitHub download.

What the app downloads is chosen by name, so these must stay as they are:

- the stable asset names in `update.StableNamePackage` (`octays-darwin-<arch>.zip`,
  `octays-linux-<arch>.tar.gz`, `octays_<arch>.deb`,
  `octays-windows-<arch>-setup.exe`, `octays-windows-<arch>.zip`) match what
  `viva package` produces, after the mirror takes the version out;
- each Linux architecture also carries `octays-<version>-linux-<arch>.PKGBUILD`
  and `.SRCINFO`, which install the released `tar.gz` under `/opt` and link it
  into `/usr/bin`; they are release assets, not packages the app downloads;
- `latest.json` keeps `version`, `tag` (`v` plus the version) and, per file, `name`,
  `size`, `sha256` and `signature`;
- the release carries `SIGNATURES`, one `name<TAB>base64` line per package, and
  the mirror only folds a signature in for a file it names.

Without Apple signing credentials, the macOS release job seals the complete app
bundle with an ad-hoc signature before packaging it. Install the first release
with this updater manually. It accepts a newer full ZIP authenticated with the
embedded Octays package-signing key, then checks the bundle seal, identifier
and version. Developer ID installations also require the same signing team.
Developer ID candidates must pass Gatekeeper assessment. macOS opens the new
app through Launch Services and may require user approval. The helper keeps
the previous bundle until the new instance opens its first window and restores
it if launch fails. macOS uses full ZIPs for both signing modes.

A Windows installer that is signed must have the same subject as a signed running
copy. An unsigned Windows installer is accepted on the strength of the update
signature alone, which is what lets Windows update without a code-signing
certificate.

Only a user-owned installation replaces its own files (an app bundle in a writable folder,
the per-user Windows installer, a self-managed portable ZIP, a Linux `install.sh` prefix). On Windows, custom
directories are recognised from the application's per-user uninstall registration
and still require the uninstaller and write access. The helper passes that exact
directory to the installer. A dpkg-registered `/usr/bin/octays` selects the signed
DEB for the installed architecture. After checksum and release-signature checks,
Octays quits and its unprivileged helper requests administrator authorization via
`pkexec /usr/bin/octays install-deb`. The privileged entrypoint copies the user-owned
package to a private root-owned directory and verifies the copy against the embedded
release key before invoking `dpkg --install`. The helper starts Octays again as the
original user, even after authorization is cancelled or installation fails. Failed
attempts keep the downloaded package for a checked retry. This does not make dpkg
transactional: a failure during package unpacking or maintainer scripts may require
repair with the system package manager. Missing Polkit, unregistered system installs,
Snap, Flatpak, and all-users Windows installations use the manual update path.
An unregistered writable Windows copy with a writable `octays-data` marker selects
the signed portable ZIP. The updater extracts and checks its executable before
the helper replaces `octays.exe` and the `conpty` runtime folder; the data folder,
vault key and every other file are untouched.
Scoop's version directories remain externally managed and use `scoop update octays`.

The replacement is made by a helper that outlives the app and waits for the
desktop process to exit. On Windows, stdio MCP servers may still be using the
installed executable. The helper first renames that image into a private backup
directory on the installation's volume, then runs the installer at the original
path. Existing MCP connections continue on the retired image; later launches use
the new version. A failed installation restores the previous executable (not a
transactional rollback of every installer change). Retired images still held by
processes are left in place and cleaned on a later successful update.

On macOS the helper is a copy of the whole bundle,
not of the executable: a Developer ID signature covers the bundle's `Info.plist`,
and the executable on its own no longer verifies, so the system kills it as it
starts (exit 137, `amfid` logs `Code=-420`) and nothing is replaced. The app
watches the helper for a moment after starting it and, if it dies at once, shows
the failure instead of quitting. A development build signed with `--identifier`
alone does not bind the `Info.plist`, so it cannot show this failure.

## The package matrix

Every release carries the packages below for every platform and architecture:

| Platform | arm64 | amd64 |
| --- | --- | --- |
| macOS | `.dmg`, `.zip` | `.dmg`, `.zip` |
| Windows | `.exe` installer, portable `.zip` | `.exe` installer, portable `.zip` |
| Linux | `.deb`, `.tar.gz` | `.deb`, `.tar.gz` |

The macOS `.zip` holds the same signed bundle; it is what the
in-app updater downloads, so a release without it would leave macOS unable to
update in place. With notarization credentials, `viva package` notarizes the bundle and staples its ticket
before the zip is written, so the app that comes out of the zip is accepted
without asking Apple, which is what the updater's Gatekeeper check needs on a
machine that is offline or cannot reach the notarization service; the `.dmg` is
notarized and stapled separately, because the system judges the image itself
when it is opened.

The Windows `.zip` is the portable copy, made by `tools/portablezip` from the same
signed program the installer carries: `octays.exe` beside the `conpty` runtime
folder and a `octays-data` folder, which is what switches Octays to keeping its data
next to itself (`internal/datadir`). The `conpty` folder is the Windows local
terminal's ConPTY pair; the installer carries the same tree.
Self-managed copies can update in place using this signed ZIP, without overwriting
their data. Scoop-managed copies must use `scoop update octays`; read-only or otherwise
unsupported copies still go to the download page.

A signed release also carries `SIGNATURES`, the minisign signature of every
package. That is 18 release assets: the packages above, the two PKGBUILD and
.SRCINFO files for each Linux architecture, `SHA256SUMS` and `SIGNATURES`.

`tools/release.sh` refuses to upload when one of those is missing, so a run with
a broken makensis stops instead of publishing a release with a hole in it. The
installers are built on Linux; makensis on Apple Silicon crashes (NSIS issue
#1333), which is why `--platforms windows` on a Mac only warns.

## What has been checked

The macOS signing, notarization and stapling were run for real, with a Developer ID
and Apple's notary service, on a throwaway app: Gatekeeper reports *Notarized
Developer ID* for both the `.dmg` and the stapled `.app`. The Windows signing was run
for real with `osslsigncode` and a self-signed certificate, including the
installer and a DigiCert timestamp, and the signed installer installed. Not run: the
workflow itself on GitHub, the import of a `.p12` for a certificate Apple trusts,
`signtool`, and a certificate from a Windows certificate authority.

The update signature was checked against a real build: `tools/release.sh
--platforms linux` signed a release directory with the key, `tools/updatesign
verify` accepted every package, and a changed byte, another version and another
file name were each refused. Not run: the signing step on GitHub's runners, a
Windows installation replacing itself in place, and the update dialog against a
signed feed.
