#!/usr/bin/env bash
# Installs Tilt, which the Tiltfile at the root of the repository needs. The Dev Container
# starts this script when it is created, and the script runs in the Dev Container.
set -euo pipefail

# The script stops at the first command that fails, and says where.
trap 'echo ".devcontainer/install-tilt.sh stopped: the command at line $LINENO failed" >&2' ERR

version=0.38.0

# The archive of the release for the processor of the Dev Container, with its checksum
# from the file checksums.txt of the release. A release can be replaced by other content,
# so the download is checked.
case "$(uname -m)" in
  aarch64)
    processor=arm64
    sha256=73d77eb5f1a3e7677006c2e624c0373585840d306c4c0f84d5d054c174306952
    ;;
  x86_64)
    processor=x86_64
    sha256=678bb3fbe9fe4ce6a62f67fd7c560cdc661b324a72e82cfd57e2e9b20ff03261
    ;;
  *)
    echo "Tilt has no release for the processor $(uname -m)" >&2
    exit 1
    ;;
esac

archive=$(mktemp)
trap 'rm -f "$archive"' EXIT
release_url=https://github.com/tilt-dev/tilt/releases/download/v$version
curl -fsSL "$release_url/tilt.$version.linux.$processor.tar.gz" -o "$archive"
echo "$sha256  $archive" | sha256sum --check --quiet

# The folder of the programs that Go installs is in the PATH of the Dev Container, and
# kind is there too.
tar --extract --gzip --file "$archive" --directory "$(go env GOPATH)/bin" tilt
