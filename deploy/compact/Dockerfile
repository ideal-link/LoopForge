# Deliberately independent of all previous platform releases.
FROM local/loopforge-runtime:compact-v1
ARG REVISION
ARG BUILD_DATE
ARG RELEASE_VERSION
COPY app/ /app/
ENV LOOPFORGE_BUILD_DATE=${BUILD_DATE} \
    LOOPFORGE_RELEASE_VERSION=v${RELEASE_VERSION} \
    LOOPFORGE_BROWSER_RELEASE_IMAGE=ghcr.io/tencent/loopforge:browser-${RELEASE_VERSION}
LABEL io.loopforge.compact.release="1" \
      org.opencontainers.image.revision=${REVISION} \
      org.opencontainers.image.created=${BUILD_DATE} \
      org.opencontainers.image.title="LoopForge" \
      io.loopforge.browser-image=${LOOPFORGE_BROWSER_RELEASE_IMAGE} \
      org.opencontainers.image.version=${RELEASE_VERSION}
ENTRYPOINT ["/app/bin/agentflow"]
