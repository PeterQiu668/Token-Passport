FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
COPY go.mod ./
COPY pkg ./pkg
COPY services/gateway ./services/gateway
RUN go test ./services/gateway/... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gateway ./services/gateway/cmd/gateway

FROM alpine:3.22
RUN addgroup -S passport && adduser -S -G passport passport
COPY --from=build /out/gateway /usr/local/bin/gateway
USER passport
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/gateway"]
