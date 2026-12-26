FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.5-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist
RUN go build -trimpath -ldflags="-s -w" -o /out/mc-panel ./cmd/mc-panel
RUN mkdir -p /out/data && chown 65532:65532 /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mc-panel /usr/local/bin/mc-panel
COPY --from=build --chown=65532:65532 /out/data /data
ENV MC_PANEL_HTTP_ADDR=:8080 \
    MC_PANEL_DB_DRIVER=sqlite \
    MC_PANEL_DB_DSN=/data/mc-panel.db
EXPOSE 8080
USER 65532:65532
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/mc-panel"]
