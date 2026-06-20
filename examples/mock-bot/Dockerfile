# Сборка приложения
FROM golang:1.24.3-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o mock-bot ./examples/mock-bot

# Финальный легковесный образ
FROM alpine:3.21
WORKDIR /app
COPY --from=builder /app/mock-bot .
ENTRYPOINT ["./mock-bot"]
