FROM golang:1.25-alpine AS builder

WORKDIR /application
COPY . .

RUN go build -o ovh-ddns-updater

FROM alpine:3.19

WORKDIR /application

COPY --from=builder /application/ovh-ddns-updater .

CMD ["./ovh-ddns-updater"]