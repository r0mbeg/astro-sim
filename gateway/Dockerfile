FROM golang:1.25 AS builder
WORKDIR /workspace
COPY . .
RUN cd gateway && CGO_ENABLED=0 go build -o /bin/gateway ./cmd/gateway

FROM scratch
COPY --from=builder /bin/gateway /gateway
EXPOSE 8080
ENTRYPOINT ["/gateway"]
