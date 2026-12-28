FROM golang:1.23-alpine AS build
WORKDIR /src

# 先に go.mod をコピーして依存関係を取得する
COPY go.mod ./
RUN go mod download

# ソースをコピーした後、go.sum を生成・整合させてからビルドする
COPY . .
RUN go mod tidy && go mod verify
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server .

FROM alpine:3.21
RUN adduser -D -H -u 10001 app
WORKDIR /app
COPY --from=build /out/server /app/server
COPY dashboard /app/dashboard
USER app
EXPOSE 8080
CMD ["/app/server"]
