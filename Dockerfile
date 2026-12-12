# FileVault API image. Build context: repository root.
FROM golang:1.25-alpine AS build

WORKDIR /app

COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /filevault ./cmd/server

FROM alpine:3.21

RUN adduser -D -H filevault \
    && mkdir -p /data/uploads \
    && chown filevault:filevault /data/uploads

WORKDIR /app
COPY --from=build /filevault /app/filevault

USER filevault

ENV PORT=4007 \
    FILEVAULT_STORAGE_PATH=/data/uploads

EXPOSE 4007

ENTRYPOINT ["/app/filevault"]
