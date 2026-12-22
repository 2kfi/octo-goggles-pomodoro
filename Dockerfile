FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/octo-goggles ./cmd/octo-goggles

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/octo-goggles /app/octo-googles
ENV PORT=8080
ENV DATA_DIR=/data
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/app/octo-googles"]
