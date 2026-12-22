# Multi-stage build for Cloud Web mode (GCP Mumbai)
FROM node:22-alpine AS frontend-build
WORKDIR /app/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26-alpine AS backend-build
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Kolkata
WORKDIR /app
COPY --from=backend-build /out/server /app/server
COPY --from=frontend-build /app/frontend/dist /app/web
EXPOSE 8080
ENTRYPOINT ["/app/server"]
