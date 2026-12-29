# Adds the extensions and settings of a devcontainer.json to an image (editor.js). The image keeps
# the user of the base image, coder (UID 1000).
ARG IMAGE
FROM ${IMAGE}
USER root
COPY editor.js devcontainer.json /tmp/ide-editor/
RUN /usr/lib/code-server/lib/node /tmp/ide-editor/editor.js install /tmp/ide-editor/devcontainer.json \
    && rm -r /tmp/ide-editor
USER 1000:1000
