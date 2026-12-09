# Etapa de build: compila un binario estático (CGO deshabilitado) para poder usar una imagen final mínima.
FROM golang:1.26-alpine AS build
WORKDIR /src

# Copiar primero go.mod/go.sum permite cachear la descarga de dependencias entre builds.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Compila todos los comandos: el API y el migrador comparten imagen.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# Etapa final: distroless no tiene shell ni gestor de paquetes y corre como usuario no root.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/api /api
COPY --from=build /out/migrate /migrate
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/api"]
