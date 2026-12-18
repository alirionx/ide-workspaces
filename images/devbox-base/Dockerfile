# Base workspace image of ide-workspaces (FP2-F-14, docs/adr/0008): code-server on Debian with the
# user coder (UID/GID 1000). Template images build on top of it and keep its entrypoint contract:
# the entrypoint seeds /home/coder, then runs the arguments the operator passes (code-server ...).
ARG DEBIAN_IMAGE=debian:trixie-slim
# The Docker CLI with its compose and buildx plugins (FP12-F-05); it talks to the rootless dockerd
# of the Docker sidecar (images/dockerd, ADR-0020) through DOCKER_HOST, which the operator sets only
# for templates with Docker. Keep it on the major version of images/dockerd.
ARG DOCKER_CLI_IMAGE=docker:29.10.1-cli

FROM ${DOCKER_CLI_IMAGE} AS docker-cli

FROM ${DEBIAN_IMAGE}
# code-server version without the leading "v", from versions.yaml (workspace.code-server).
ARG CODE_SERVER_VERSION
ARG TARGETARCH

LABEL org.opencontainers.image.source="https://github.com/alirionx/ide-workspaces" \
      org.opencontainers.image.description="ide-workspaces base workspace image with code-server" \
      org.opencontainers.image.licenses="Apache-2.0"

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Security updates of the base image's packages come in with every build (apt-get upgrade), not
# only with a new base image (make image-scan, FP6-F-05).
# libatomic1: Node.js 26 and later need it, so the Node Feature fails without it (FP-11).
# hadolint ignore=DL3005,DL3008
RUN test -n "${CODE_SERVER_VERSION}" || { echo "CODE_SERVER_VERSION is required" >&2; exit 1; } \
    && apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && apt-get install -y --no-install-recommends \
         bash-completion ca-certificates curl git less libatomic1 locales openssh-client procps \
         tini \
    && arch="${TARGETARCH:-$(dpkg --print-architecture)}" \
    && curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 -o /tmp/code-server.deb \
         "https://github.com/coder/code-server/releases/download/v${CODE_SERVER_VERSION}/code-server_${CODE_SERVER_VERSION}_${arch}.deb" \
    && apt-get install -y --no-install-recommends /tmp/code-server.deb \
    && sed -i 's/^# *\(en_US.UTF-8\)/\1/' /etc/locale.gen && locale-gen \
    && rm -rf /tmp/code-server.deb /var/lib/apt/lists/* \
    && groupadd --gid 1000 coder \
    && useradd --uid 1000 --gid 1000 --create-home --shell /bin/bash coder

COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker-cli /usr/local/libexec/docker/cli-plugins/docker-buildx /usr/local/libexec/docker/cli-plugins/docker-compose \
     /usr/local/libexec/docker/cli-plugins/
RUN docker completion bash > /usr/share/bash-completion/completions/docker
COPY rootfs/ /
# The home skeleton: Debian's shell files plus the ide-workspaces additions.
RUN chmod 0755 /usr/local/bin/ide-entrypoint \
    && cp /etc/skel/.bashrc /etc/skel/.profile /etc/skel-ide/ \
    && cat /etc/skel-ide/.bashrc.d.ide >> /etc/skel-ide/.bashrc && rm /etc/skel-ide/.bashrc.d.ide

ENV LANG=en_US.UTF-8 \
    HOME=/home/coder \
    SHELL=/bin/bash
USER 1000:1000
WORKDIR /home/coder
EXPOSE 8080

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/ide-entrypoint"]
# The operator passes the same arguments (internal/builder); this default serves `docker run`.
CMD ["code-server", "--bind-addr", "0.0.0.0:8080", "--auth", "none", "--disable-telemetry", \
     "--disable-update-check", "/home/coder/project"]
