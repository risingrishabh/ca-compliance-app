# Multi-stage multi-arch build (linux/arm64 and linux/amd64)
FROM node:22-alpine AS frontend-build
WORKDIR /app/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26-alpine AS backend-build
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/seed-demo ./cmd/seed-demo

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Kolkata \
    WEB_DIST_DIR=/app/web
WORKDIR /app
COPY --from=backend-build /out/server /app/server
COPY --from=backend-build /out/migrate /app/migrate
COPY --from=backend-build /out/seed-demo /app/seed-demo
COPY --from=frontend-build /app/frontend/dist /app/web
EXPOSE 8080
ENTRYPOINT ["/app/server"]
