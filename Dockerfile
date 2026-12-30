# Etapa 1: Compilación del binario estático en Go
FROM golang:alpine AS build
ENV GOTOOLCHAIN=auto
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /app/server ./cmd/server

# Etapa 2: Imagen final minimalista (~18 MB, arranque en milisegundos)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=build /app/server /app/server

ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/app/server"]
