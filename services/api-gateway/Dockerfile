FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/api-gateway/go.mod services/api-gateway/go.sum* ./services/api-gateway/
RUN cd services/api-gateway && go mod download

COPY pkg/ ./pkg/
COPY services/api-gateway/ ./services/api-gateway/

RUN cd services/api-gateway && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/api-gateway ./cmd/api-gateway

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/api-gateway /usr/local/bin/api-gateway
USER nonroot
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/api-gateway"]
