# momail with motoss in one image: momail runs the tosser (its "tosser"
# job), so motoss must be in the mailer's container. Both are built from
# their release tags on GitHub.

FROM golang:1.25-alpine AS build
RUN apk add --no-cache git
ARG MOMAIL_VERSION=v0.6.2-alpha
ARG MOTOSS_VERSION=v0.4.0
RUN git clone --depth 1 --branch "$MOMAIL_VERSION" https://github.com/uncleeugene/momail.git /src/momail \
 && cd /src/momail \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/momail .
RUN git clone --depth 1 --branch "$MOTOSS_VERSION" https://github.com/uncleeugene/motoss.git /src/motoss \
 && cd /src/motoss \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/motoss ./cmd/motoss

FROM alpine:latest
RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 1000 ftn
COPY --from=build /out/momail /out/motoss /usr/local/bin/
USER ftn
WORKDIR /home/ftn
# BinkP, and the API (for moread, on the compose network).
EXPOSE 24554 8080
# Both find /etc/ftn/node.yaml without -c.
ENTRYPOINT ["momail"]
