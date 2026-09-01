# syntax=docker/dockerfile:1
FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build

WORKDIR /src
COPY go.mod ./
COPY pkg ./pkg
COPY services/transport-adapter ./services/transport-adapter
COPY tests/provider-adapters/fixtures ./tests/provider-adapters/fixtures
RUN test -z "$(gofmt -l ./services/transport-adapter)" && \
    go vet ./services/transport-adapter && \
    go test ./services/transport-adapter && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/transport-adapter ./services/transport-adapter

FROM alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce
RUN apk add --no-cache ca-certificates && \
    addgroup -S -g 65532 passport && \
    adduser -S -D -H -u 65532 -G passport passport
COPY --from=build /out/transport-adapter /usr/local/bin/transport-adapter
USER 65532:65532
EXPOSE 8082
ENTRYPOINT ["/usr/local/bin/transport-adapter"]
