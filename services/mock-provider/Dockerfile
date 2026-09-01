# syntax=docker/dockerfile:1
FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build

WORKDIR /src
COPY go.mod ./
COPY services/mock-provider ./services/mock-provider
RUN test -z "$(gofmt -l ./services/mock-provider)" && \
    go vet ./services/mock-provider && \
    go test ./services/mock-provider && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mock-provider ./services/mock-provider

FROM alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce
RUN addgroup -S -g 65532 passport && \
    adduser -S -D -H -u 65532 -G passport passport
COPY --from=build /out/mock-provider /usr/local/bin/mock-provider
USER 65532:65532
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/mock-provider"]
