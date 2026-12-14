#!/bin/sh
# Builds the image with the builder this machine has.
#
# The script uses docker or podman when either works. On a machine with no
# docker daemon and where rootless podman cannot map a range of subuids (for
# example inside an unprivileged LXC container, where the kernel refuses
# `newuidmap`'s write to uid_map), it falls back to buildah with one uid:
#
#   vfs, because overlay needs the ids;
#   ignore_chown_errors, because a layer that chowns to 42 has to be allowed
#     to fail when 42 does not exist in the namespace;
#   the oci runtime, because chroot isolation calls setgroups and a
#     single-uid namespace has setgroups denied;
#   --network host, because pasta cannot set up a net namespace here;
#   APT_SANDBOX_USER=root, because apt drops to _apt and cannot.
#
# None of that is in the Dockerfile except the one build arg. On a machine with
# a working builder the first two branches run and none of it applies.
set -eu

tag="${IMAGE:-errata-agent:latest}"
file="${DOCKERFILE:-Dockerfile}"
commit="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo dev)}"
cd "$(dirname "$0")/.."

if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    echo "building $tag with docker"
    exec docker build -f "$file" --build-arg "COMMIT=$commit" -t "$tag" .
fi

if command -v podman >/dev/null 2>&1 && podman info >/dev/null 2>&1; then
    echo "building $tag with podman"
    exec podman build -f "$file" --build-arg "COMMIT=$commit" -t "$tag" .
fi

if command -v buildah >/dev/null 2>&1; then
    echo "building $tag with buildah (single-uid fallback: see docker/build.sh)"
    exec buildah unshare -- buildah bud -f "$file" \
        --storage-driver vfs \
        --storage-opt vfs.ignore_chown_errors=true \
        --isolation oci \
        --network host \
        --build-arg "COMMIT=$commit" \
        --build-arg APT_SANDBOX_USER=root \
        -t "$tag" .
fi

echo "no container builder on this machine: docker has no daemon, podman cannot" >&2
echo "map subuids, and buildah is not installed." >&2
echo "The image builds anywhere with docker or rootful podman." >&2
exit 1
