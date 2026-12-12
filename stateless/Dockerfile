# Image for the stateless service. scripts/deploy.sh builds it from the repo root:
#   docker build --platform linux/arm64 -f stateless/Dockerfile -t stateless-api .
# Go cross-compiles, so the build stage runs natively on any machine.

FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /api ./stateless/cmd/api

FROM gcr.io/distroless/static-debian12
COPY --from=build /api /api
EXPOSE 8080
ENTRYPOINT ["/api"]
