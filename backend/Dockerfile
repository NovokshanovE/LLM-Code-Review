FROM golang:1.22-alpine AS build

WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY backend ./backend
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/review-api ./backend/cmd/server

FROM alpine:3.20

RUN apk add --no-cache ca-certificates docker-cli
COPY --from=build /out/review-api /usr/local/bin/review-api
EXPOSE 8080
ENTRYPOINT ["review-api"]
