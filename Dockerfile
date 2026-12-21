FROM golang:1.27-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/hashcrab/ cmd/hashcrab/
COPY internal/ internal/
COPY web/ web/
ARG VERSION
ARG REVISION
RUN test -n "$VERSION" && test -n "$REVISION" && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -buildvcs=false -trimpath \
    -ldflags="-s -w -X main.version=$VERSION -X main.revision=$REVISION" -o /out/hashcrab ./cmd/hashcrab

FROM scratch AS app
ARG VERSION
ARG REVISION
LABEL org.opencontainers.image.source="https://github.com/psewdon1m/hashcrab" \
      org.opencontainers.image.revision="$REVISION" \
      org.opencontainers.image.version="$VERSION"
COPY --from=build /out/hashcrab /usr/bin/hashcrab
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
USER 61123:61123
ENTRYPOINT ["/usr/bin/hashcrab"]
CMD ["serve", "--config", "/configuration/lab.yaml", "--listen", "0.0.0.0:8080"]

FROM scratch AS reader
ARG VERSION
ARG REVISION
LABEL org.opencontainers.image.source="https://github.com/psewdon1m/hashcrab" \
      org.opencontainers.image.revision="$REVISION" \
      org.opencontainers.image.version="$VERSION"
COPY --from=build /out/hashcrab /usr/bin/hashcrab
USER 61124:61124
ENTRYPOINT ["/usr/bin/hashcrab", "twins-reader"]
CMD ["--config", "/configuration/reader.yaml", "--root", "/published", "--socket", "/socket/reader.sock"]
