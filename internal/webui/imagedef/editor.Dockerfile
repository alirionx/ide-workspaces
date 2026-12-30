# Adds the extensions, settings (editor.js) and command-line tools (tools.js) of a devcontainer.json
# to an image. The image keeps the user of the base image, coder (UID 1000).
ARG IMAGE
FROM ${IMAGE}
USER root
COPY editor.js tools.js devcontainer.json /tmp/ide-editor/
RUN /usr/lib/code-server/lib/node /tmp/ide-editor/editor.js install /tmp/ide-editor/devcontainer.json
# The token only raises GitHub's limit for downloads; it is in no layer and not in the history.
RUN --mount=type=secret,id=github_token \
    /usr/lib/code-server/lib/node /tmp/ide-editor/tools.js install /tmp/ide-editor/devcontainer.json
RUN /usr/lib/code-server/lib/node /tmp/ide-editor/tools.js complete && rm -r /tmp/ide-editor
USER 1000:1000
