# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS builder
WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/buddha-cms-example-api .

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app

COPY --from=builder /out/buddha-cms-example-api /app/buddha-cms-example-api

ENV PORT=8082
EXPOSE 8082

USER nonroot:nonroot
ENTRYPOINT ["/app/buddha-cms-example-api"]
