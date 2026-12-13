FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY static ./static
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /loft-web .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /loft-web /loft-web
# Hosting platforms set PORT themselves; this is the fallback.
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/loft-web"]
