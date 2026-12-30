# Juliet Photography — Backend API (Go)

Backend reescrito en **Go** como reemplazo 100% compatible con la base de datos PostgreSQL existente y el contrato REST original de Spring Boot.

## Mejoras clave vs Spring Boot
- **Arranque en milisegundos** y consumo de RAM ~15–30 MB (ideal para Render / Fly.io / VPS).
- **Imagen Docker final ~18 MB** (binario estático sobre Alpine).
- **Caché en memoria (TTL 20m)** + headers `Cache-Control: public, max-age=60, stale-while-revalidate=300`, `ETag` (304) y compresión `Gzip`.
- **Compatibilidad total con variables de entorno previas**: soporta `DATABASE_URL` y también `SPRING_DATASOURCE_URL` (`jdbc:postgresql://...`) + usuario/contraseña.
- **Seguridad mejorada**: sin secretos de producción hardcodeados y soporte para verificación de firma HMAC `x-signature` de webhooks de Mercado Pago (`MP_WEBHOOK_SECRET`).

## Ejecución local
```bash
cp .env.example .env
go run ./cmd/server
```

## Tests & Build
```bash
go test -v ./...
go build -o server ./cmd/server
```
