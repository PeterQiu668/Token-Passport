FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY pkg ./pkg
COPY services/control-api ./services/control-api
RUN --mount=type=cache,target=/root/.cache/go-build \
    GOMAXPROCS=1 CGO_ENABLED=0 go test -p=1 -mod=vendor ./services/control-api/... && \
    GOMAXPROCS=1 CGO_ENABLED=0 go build -p=1 -mod=vendor -trimpath -ldflags="-s -w" -o /out/control-api ./services/control-api

FROM scratch
COPY --from=build /out/control-api /control-api
USER 65532:65532
EXPOSE 8081
ENTRYPOINT ["/control-api"]
