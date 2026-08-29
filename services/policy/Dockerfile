FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
COPY go.mod ./
COPY pkg ./pkg
COPY services/policy ./services/policy
RUN go test ./services/policy/... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/policy ./services/policy/cmd/policy

FROM alpine:3.22
RUN addgroup -S passport && adduser -S -G passport passport
COPY --from=build /out/policy /usr/local/bin/policy
USER passport
EXPOSE 8082
ENTRYPOINT ["/usr/local/bin/policy"]
