FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/truck-svc/go.mod services/truck-svc/go.sum* ./services/truck-svc/
RUN cd services/truck-svc && go mod download

COPY pkg/ ./pkg/
COPY services/truck-svc/ ./services/truck-svc/

RUN cd services/truck-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/truck-svc ./cmd/truck-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/truck-svc /usr/local/bin/truck-svc
USER nonroot
EXPOSE 8084
ENTRYPOINT ["/usr/local/bin/truck-svc"]
