FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY pkg ./pkg
COPY services/gateway ./services/gateway
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go test -mod=vendor ./services/gateway/... && \
    CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/gateway ./services/gateway/cmd/gateway

FROM alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce
RUN addgroup -S passport && adduser -S -G passport passport
COPY --from=build /out/gateway /usr/local/bin/gateway
USER passport
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/gateway"]
