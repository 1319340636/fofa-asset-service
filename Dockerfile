FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/asset-service .

FROM alpine:3.23
WORKDIR /app
COPY --from=builder /out/asset-service /app/asset-service
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app/asset-service"]
