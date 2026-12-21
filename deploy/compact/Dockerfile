# Deliberately independent of all previous platform releases.
FROM local/loopforge-runtime:compact-v1
ARG REVISION
ARG BUILD_DATE
COPY app/ /app/
ENV LOOPFORGE_BUILD_DATE=${BUILD_DATE}
LABEL io.loopforge.compact.release="1" \
      org.opencontainers.image.revision=${REVISION} \
      org.opencontainers.image.created=${BUILD_DATE} \
      org.opencontainers.image.title="LoopForge" \
      org.opencontainers.image.version="0.4.5"
ENTRYPOINT ["/app/bin/agentflow"]
