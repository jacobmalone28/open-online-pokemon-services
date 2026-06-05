# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/oops ./cmd

FROM alpine:3.22
RUN adduser -D -u 10001 appuser
USER appuser
WORKDIR /app

COPY --from=builder /out/oops /app/oops

EXPOSE 8080
ENTRYPOINT ["/app/oops"]
