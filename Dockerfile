FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY docs ./docs
RUN CGO_ENABLED=0 go build -o /api ./cmd/api

FROM alpine:3.22
COPY --from=build /api /api
USER 65532:65532
ENTRYPOINT ["/api"]
