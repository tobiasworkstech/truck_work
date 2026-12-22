FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/ticket-svc/go.mod services/ticket-svc/go.sum* ./services/ticket-svc/
RUN cd services/ticket-svc && go mod download

COPY pkg/ ./pkg/
COPY services/ticket-svc/ ./services/ticket-svc/

RUN cd services/ticket-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/ticket-svc ./cmd/ticket-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/ticket-svc /usr/local/bin/ticket-svc
USER nonroot
EXPOSE 8082
ENTRYPOINT ["/usr/local/bin/ticket-svc"]
