# SIMULATED bank. Build context is this directory (standard library only).
FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY go.mod ./
COPY *.go ./

RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/bank-sim . && mkdir /out/data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/bank-sim /usr/local/bin/bank-sim
# Writable by the runtime user, for an optional snapshot volume.
COPY --from=build --chown=nonroot:nonroot /out/data /data
USER nonroot
EXPOSE 8099
ENTRYPOINT ["/usr/local/bin/bank-sim"]
