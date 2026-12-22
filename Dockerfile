FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build
WORKDIR /src
ARG TARGETOS
ARG TARGETARCH
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/octo-goggles ./cmd/octo-goggles

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/octo-goggles /app/octo-goggles
ENV PORT=8080
ENV DATA_DIR=/data
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/app/octo-goggles"]
