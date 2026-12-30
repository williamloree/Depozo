FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /depozo ./cmd/depozo

FROM alpine:3.23
LABEL org.opencontainers.image.source=https://github.com/williamloree/Depozo
RUN apk add --no-cache git su-exec tini ca-certificates tzdata && adduser -D -H -u 1000 depozo && mkdir /data && chown depozo /data
COPY --from=build /depozo /usr/local/bin/depozo
COPY --chmod=755 docker-entrypoint.sh /usr/local/bin/
VOLUME /data
EXPOSE 8080 80 443
HEALTHCHECK --start-period=10s CMD if [ "$DEPOZO_TLS" = auto ]; then nc -z 127.0.0.1 80; else wget -qO- http://127.0.0.1:8080/healthz; fi >/dev/null || exit 1
ENTRYPOINT ["tini", "--", "docker-entrypoint.sh"]
CMD ["serve"]
