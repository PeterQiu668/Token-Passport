FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY pkg ./pkg
COPY services/gateway ./services/gateway
RUN CGO_ENABLED=0 go test -mod=vendor ./services/gateway/... && \
    CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/gateway ./services/gateway/cmd/gateway

FROM token-passport-gateway:latest
COPY --from=build /out/gateway /usr/local/bin/gateway
