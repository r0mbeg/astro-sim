FROM golang:1.25 AS builder
WORKDIR /workspace
COPY . .
RUN cd sim-service && CGO_ENABLED=0 go build -o /bin/sim-service ./cmd/sim-service

FROM scratch
COPY --from=builder /bin/sim-service /sim-service
EXPOSE 50051
ENTRYPOINT ["/sim-service"]
