# Two stages: compile with the Go toolchain, ship only the static binary.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# CGO off: a static binary that runs on a distroless image with no libc.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /runner ./cmd/runner

# distroless/static: no shell, no package manager, runs as an unprivileged user.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /runner /runner
EXPOSE 8080
# No curl in the image: the binary checks itself.
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s CMD ["/runner", "health"]
ENTRYPOINT ["/runner"]
CMD ["serve"]
