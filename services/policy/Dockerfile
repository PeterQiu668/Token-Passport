FROM golang:1.27-alpine@sha256:4c9fe60190a2a3350ddc51de80d0224b8a6698d12bdfc999fee45ea9d6c46dbc AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY pkg ./pkg
COPY services/policy ./services/policy
RUN go test -mod=vendor ./services/policy/... && CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/policy ./services/policy/cmd/policy

FROM alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce
RUN addgroup -S passport && adduser -S -G passport passport
COPY --from=build /out/policy /usr/local/bin/policy
USER passport
EXPOSE 8082
ENTRYPOINT ["/usr/local/bin/policy"]
