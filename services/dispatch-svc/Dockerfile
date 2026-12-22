FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/dispatch-svc/go.mod services/dispatch-svc/go.sum* ./services/dispatch-svc/
RUN cd services/dispatch-svc && go mod download

COPY pkg/ ./pkg/
COPY services/dispatch-svc/ ./services/dispatch-svc/

RUN cd services/dispatch-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/dispatch-svc ./cmd/dispatch-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/dispatch-svc /usr/local/bin/dispatch-svc
USER nonroot
EXPOSE 8081
ENTRYPOINT ["/usr/local/bin/dispatch-svc"]
