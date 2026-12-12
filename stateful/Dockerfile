# Image for the owner node. scripts/deploy.sh builds it from the repo root:
#   docker build --platform linux/arm64 -f stateful/Dockerfile -t owner-node .
# Go cross-compiles, so the build stage runs natively on any machine.

FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /owner ./stateful/cmd/owner

FROM gcr.io/distroless/static-debian12
COPY --from=build /owner /owner
EXPOSE 8080
ENTRYPOINT ["/owner"]
