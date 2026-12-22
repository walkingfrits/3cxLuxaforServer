FROM golang:1.22 AS build
WORKDIR /src
COPY src/ ./
RUN go mod tidy && CGO_ENABLED=0 go build -o /out/server .

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/server /server
COPY src/frontend /frontend
ENV FRONTEND_DIR=/frontend
EXPOSE 8080
ENTRYPOINT ["/server"]
