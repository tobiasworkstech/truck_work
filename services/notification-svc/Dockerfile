FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/notification-svc/go.mod services/notification-svc/go.sum* ./services/notification-svc/
RUN cd services/notification-svc && go mod download

COPY pkg/ ./pkg/
COPY services/notification-svc/ ./services/notification-svc/

RUN cd services/notification-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/notification-svc ./cmd/notification-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/notification-svc /usr/local/bin/notification-svc
USER nonroot
# /healthz + /metrics only
EXPOSE 8087
ENTRYPOINT ["/usr/local/bin/notification-svc"]
