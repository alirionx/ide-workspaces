# Docker sidecar of workspaces whose template enables Docker (FP12-F-04, docs/adr/0020): rootless
# dockerd as UID 1000 in a pod with its own user namespace (hostUsers: false), serving only the Unix
# socket the workspace container shares.
#
# Base image: the official rootless Docker-in-Docker image; Renovate updates the tag. Verified on
# 2026-12-10 with 29.10.1 on kind (Kubernetes v1.37.0, containerd 2.3.4, kernel 6.18), see
# ADR-0020: rootlesskit needs sub-UIDs inside the pod's range 0-65535 (the image's 100000:65536 lies
# outside it), seccomp and AppArmor Unconfined, procMount Unmasked and /dev/net/tun for slirp4netns;
# storage driver overlayfs, cgroup driver none. Keep the Docker CLI of images/devbox-base on the
# same major version.
ARG DOCKER_IMAGE=docker:29.10.2-dind-rootless

FROM ${DOCKER_IMAGE}

LABEL org.opencontainers.image.source="https://github.com/alirionx/ide-workspaces" \
      org.opencontainers.image.description="ide-workspaces Docker sidecar: rootless dockerd for workspaces" \
      org.opencontainers.image.licenses="Apache-2.0"

USER root
COPY rootfs/ /
# Security updates of the base image's packages come in with every build, as in images/devbox-base.
# hadolint ignore=DL3017
RUN apk upgrade --no-cache
# The user "rootless" (UID 1000) maps its containers' UIDs 1-64535 to the pod's 1001-65535 and
# 64536-65534 to the pod's 1-999, so images with files of nobody (65534) unpack; the pod's 65536
# IDs leave no room for more, and its root (0) stays unmapped. The order keeps the first range as
# before. The entry for dockremap (rootful user namespace remapping) is not used. Docker's data
# lives on the workspace's home volume, mounted at /home/coder.
RUN chmod 0755 /usr/local/bin/ide-dockerd \
    && printf "rootless:1001:64535\nrootless:1:999\n" > /etc/subuid \
    && printf "rootless:1001:64535\nrootless:1:999\n" > /etc/subgid \
    && mkdir -p /home/coder /run/user/1000 \
    && chown 1000:1000 /home/coder /run/user/1000

ENV HOME=/home/coder \
    XDG_RUNTIME_DIR=/run/user/1000
USER 1000:1000
WORKDIR /home/coder

ENTRYPOINT ["/usr/local/bin/ide-dockerd"]
