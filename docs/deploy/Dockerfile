# Build:  docker build -f docs/deploy/Dockerfile -t go-enphase .   (from the repository root)
# Run:    docker run --rm -p 9090:9090 --env-file enphase.env go-enphase
FROM golang:1.27 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /enphase .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /enphase /enphase
EXPOSE 9090
# Inside a container the endpoint must listen on all interfaces; publish the port
# only on a network you trust, as it has no authentication.
ENTRYPOINT ["/enphase", "export", "--sink", "prometheus", "--listen", "0.0.0.0:9090"]
