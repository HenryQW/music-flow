FROM debian:bookworm-slim@sha256:7ff6ba31527b9e336162fa061746c366c4b2032f4d2cff2078bea43f78efe3f8 AS tools
RUN apt-get update && apt-get install -y --no-install-recommends \
    ffmpeg=7:5.1.9-0+deb12u1 libchromaprint-tools=1.5.1-2+b1 \
    ca-certificates=20250419~deb12u2 && rm -rf /var/lib/apt/lists/*

FROM golang:1.27.3-bookworm@sha256:972b4110ba0f47539a975c31e52c64765e1ff19f2d74469ae4a595c6676e80a5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /music-flow ./cmd/music-flow

FROM tools AS runtime
RUN groupadd --gid 10001 music-flow && useradd --uid 10001 --gid 10001 --no-create-home music-flow \
    && mkdir -p /data /output/.staging /output/library /input \
    && chmod 0700 /output/.staging && chown -R 10001:10001 /data /output
COPY --from=build /music-flow /usr/local/bin/music-flow
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/music-flow"]
