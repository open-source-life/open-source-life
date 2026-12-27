FROM node:22-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN cd web && npm ci
COPY web ./web
COPY contracts ./contracts
RUN cd web && npm run build:embed

FROM golang:1.27-alpine AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY contracts ./contracts
COPY internal ./internal
COPY --from=web /src/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /out/open-source-life ./cmd/open-source-life

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 1000 osl
COPY --from=go /out/open-source-life /usr/local/bin/open-source-life
ENV OSL_HTTP_LISTEN=:8080 \
    OSL_HTTPS_LISTEN=:8443
USER osl
VOLUME ["/data"]
EXPOSE 8080 8443
ENTRYPOINT ["open-source-life", "serve", "--data-dir", "/data"]
