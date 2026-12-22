FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/payout-svc/go.mod services/payout-svc/go.sum* ./services/payout-svc/
RUN cd services/payout-svc && go mod download

COPY pkg/ ./pkg/
COPY services/payout-svc/ ./services/payout-svc/

RUN cd services/payout-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/payout-svc ./cmd/payout-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/payout-svc /usr/local/bin/payout-svc
USER nonroot
EXPOSE 8086
ENTRYPOINT ["/usr/local/bin/payout-svc"]
