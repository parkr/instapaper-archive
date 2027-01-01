FROM golang:1.27

WORKDIR /srv/instapaper-archive
COPY . .
RUN go install github.com/parkr/instapaper-archive/v2/...

ENTRYPOINT [ "instapaper-archive" ]
