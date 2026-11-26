FROM golang:1.23-alpine AS build
RUN apk add --no-cache build-base sqlite-dev
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=1 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/atonai_mcp .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tesseract-ocr tesseract-ocr-data-ben tesseract-ocr-data-eng poppler-utils \
    && adduser -D -H -u 10001 app
WORKDIR /app
COPY --from=build /out/atonai_mcp /app/atonai_mcp
COPY start.sh /app/start.sh
RUN mkdir -p /app/workspace /app/data && chown -R app:app /app && chmod +x /app/start.sh /app/atonai_mcp
USER app
ENV PORT=8080 WORKSPACE_DIR=/app/workspace SQLITE_PATH=/app/data/app.db IMAGE_SQLITE_PATH=/app/data/image-intelligence.db
EXPOSE 8080
ENTRYPOINT ["/app/start.sh"]
