# syntax=docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build

ARG VERSION=dev
ARG VCS_REF=unknown
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -buildvcs=false -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${VCS_REF}" \
    -o /out/thinkpixeltg ./cmd/thinkpixeltg \
    && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -buildvcs=false -trimpath \
    -ldflags="-s -w" -o /out/ ./cmd/migrate ./cmd/thinkpixeltg-mcp

FROM scratch
ARG VERSION=dev
ARG VCS_REF=unknown
ARG BUILD_DATE
LABEL org.opencontainers.image.title="ThinkPixelTG" \
      org.opencontainers.image.description="Governed tool gateway" \
      org.opencontainers.image.url="https://github.com/bdobrica/ThinkPixelTG" \
      org.opencontainers.image.source="https://github.com/bdobrica/ThinkPixelTG" \
      org.opencontainers.image.documentation="https://github.com/bdobrica/ThinkPixelTG/blob/main/docs/operations/configuration.md" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/ /
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/thinkpixeltg"]
ENV TPTG_HTTP_ADDRESS=:8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=2s --retries=3 \
    CMD ["/thinkpixeltg", "healthcheck", "http://127.0.0.1:8080/livez"]
