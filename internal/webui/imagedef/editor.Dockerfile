# Adds the extensions, settings (editor.js) and command-line tools (tools.js) of a devcontainer.json
# to an image. The image keeps the user of the base image, coder (UID 1000).
# IMAGE is the image with the Features, BASE the one the devcontainer.json names.
ARG IMAGE
ARG BASE=${IMAGE}

# Features run as root and may replace any program of their image, so the token never gets there: the
# tools are downloaded in the image from before the Features.
FROM ${BASE} AS tools
USER root
COPY tools.js devcontainer.json /tmp/ide-editor/
# The token only raises GitHub's limit for downloads; it is in no layer and not in the history.
RUN --mount=type=secret,id=github_token \
    /usr/lib/code-server/lib/node /tmp/ide-editor/tools.js download \
      /tmp/ide-editor/devcontainer.json /tmp/ide-tools /tmp/ide-tools.json

FROM ${IMAGE}
USER root
COPY editor.js tools.js devcontainer.json /tmp/ide-editor/
RUN /usr/lib/code-server/lib/node /tmp/ide-editor/editor.js install /tmp/ide-editor/devcontainer.json
COPY --from=tools /tmp/ide-tools/ /
COPY --from=tools /tmp/ide-tools.json /tmp/ide-editor/
RUN /usr/lib/code-server/lib/node /tmp/ide-editor/tools.js link /tmp/ide-editor/ide-tools.json
RUN /usr/lib/code-server/lib/node /tmp/ide-editor/tools.js complete && rm -r /tmp/ide-editor
USER 1000:1000
