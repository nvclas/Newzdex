# Step 1: build the program. The compiler runs on the building machine and produces
# code for the target, so no emulation is needed for other architectures.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /newzdex .

# Step 2: only the program and the certificates, nothing else. All data lives in
# PostgreSQL, see docker-compose.yml.
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /newzdex /newzdex
COPY LICENSE THIRD-PARTY-LICENSES.txt /licenses/
USER 1000:1000
ENV LISTEN=:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=6s --start-period=60s CMD ["/newzdex", "healthcheck"]
ENTRYPOINT ["/newzdex"]
