# Development: the code is bind-mounted to /src (docker-compose.override.yml);
# `go run` compiles the mounted code on every container start.
FROM golang:1.23-alpine AS dev
WORKDIR /src
EXPOSE 8090
CMD ["go", "run", "./cmd/proxy-service"]

FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/proxy-service ./cmd/proxy-service

# Production (last stage, default target).
FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget
COPY --from=build /out/ /usr/local/bin/
EXPOSE 8090
CMD ["proxy-service"]
