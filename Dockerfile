# syntax=docker/dockerfile:1.7
# Chronicle: the web interface built with Node, embedded into one static Go
# binary, run as an unprivileged user on a distroless base.

FROM node:24-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
COPY api/ /src/api/
RUN mkdir -p /src/internal/webui/dist && pnpm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
# VERSION, COMMIT and DATE are stamped into the binary (`chronicle version`). They are blank by default; the
# Makefile, release.yml and GoReleaser pass them. The build context has no .git, so nothing else can fill them in.
ARG VERSION=dev
ARG COMMIT=
ARG DATE=
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" -o /out/chronicle ./cmd/chronicle \
 && mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/chronicle /usr/local/bin/chronicle
# An empty /data owned by the nonroot user: a fresh named volume copies this ownership, so the server can write its
# database there. Distroless has no shell to create it in the final stage.
COPY --from=build --chown=65532:65532 /out/data /data
COPY LICENSE NOTICE /usr/share/doc/chronicle/
ENV CHRONICLE_HTTP_LISTEN=0.0.0.0:8090 \
    CHRONICLE_DATA_DIR=/data
VOLUME /data
EXPOSE 8090
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/usr/local/bin/chronicle", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/chronicle"]
CMD ["serve"]
