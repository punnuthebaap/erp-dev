# One image, many entrypoints (api / worker / migrate / bootstrap / seed /
# enqueue) — the same binary set runs on a $7 VPS at Stage D and on ECS Fargate
# at Stage S.
FROM golang:1.26-alpine AS build

WORKDIR /src
RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api       ./cmd/api  && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/worker    ./cmd/worker && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate   ./cmd/migrate && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bootstrap ./cmd/bootstrap && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/seed      ./cmd/seed && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/enqueue   ./cmd/enqueue

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 10001 app
ENV TZ=Asia/Kolkata

COPY --from=build /out/ /usr/local/bin/
USER app

EXPOSE 8080

# No HEALTHCHECK here on purpose. This image has four entrypoints and only `api`
# serves HTTP — a baked-in HTTP probe marks the worker permanently unhealthy, and
# on ECS that crash-loops the task. Health checks are declared per service in
# docker-compose.yml / the task definition, where the entrypoint is known.

ENTRYPOINT ["api"]
