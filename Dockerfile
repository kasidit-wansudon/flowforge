# --- Web page ---
FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json frontend/.npmrc ./
RUN npm ci --ignore-scripts
COPY frontend/ ./
RUN npm run build

# --- Server ---
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS backend
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /flowforge ./cmd/flowforge

# --- Image: with the interpreters that script tasks can use ---
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata bash curl git python3 nodejs \
    && adduser -D -u 10001 flowforge && mkdir /data && chown flowforge /data
COPY --from=backend /flowforge /usr/local/bin/flowforge
COPY --from=frontend /app/dist /srv/ui

USER flowforge
WORKDIR /home/flowforge
ENV FLOWFORGE_ADDR=:8080 FLOWFORGE_DB=/data/flowforge.db FLOWFORGE_UI=/srv/ui
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s \
    CMD wget -q --spider http://127.0.0.1:8080/api/v1/health || exit 1
ENTRYPOINT ["flowforge"]
CMD ["serve"]
