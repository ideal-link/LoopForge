# Bootstrap the Linux amd64 runtime from a trusted, clean platform image.
# Use the image filesystem only. Never snapshot a running container.
ARG SOURCE=scratch
FROM ${SOURCE} AS installed
RUN unlink /app/bin/agentflow && unlink /app/loopforge-commit
FROM scratch
COPY --from=installed / /
ENV PATH=/app/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    NODE_VERSION=22.23.5 YARN_VERSION=1.22.22 \
    LOOPFORGE_RELEASE_VERSION=v0.4.5 \
    LOOPFORGE_BROWSER_RELEASE_IMAGE=ghcr.io/tencent/loopforge:browser-0.4.5
LABEL io.loopforge.sandbox-catalog="inline" \
      io.loopforge.browser-image="ghcr.io/tencent/loopforge:browser-0.4.5" \
      io.loopforge.compact.runtime="1"
WORKDIR /app
EXPOSE 8080
