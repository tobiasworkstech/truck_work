FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/invoice-svc/go.mod services/invoice-svc/go.sum* ./services/invoice-svc/
RUN cd services/invoice-svc && go mod download

COPY pkg/ ./pkg/
COPY services/invoice-svc/ ./services/invoice-svc/

RUN cd services/invoice-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/invoice-svc ./cmd/invoice-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/invoice-svc /usr/local/bin/invoice-svc
USER nonroot
EXPOSE 8085
ENTRYPOINT ["/usr/local/bin/invoice-svc"]
