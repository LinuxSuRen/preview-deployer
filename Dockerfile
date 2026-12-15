FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
# Pin pnpm explicitly: corepack would resolve the latest release, and pnpm 10+
# blocks dependency build scripts unless web/pnpm-workspace.yaml allows them.
RUN npm install -g pnpm@12.29.0 && pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG VERSION=v0.0.0-dev
ARG COMMIT=none
ARG DATE=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /out/preview-deployer ./cmd/preview-deployer

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/preview-deployer /preview-deployer
USER nonroot
EXPOSE 8020
ENTRYPOINT ["/preview-deployer"]
