FROM postgres:16-alpine

ENV TZ=Asia/Shanghai \
    POSTGRES_USER=fde \
    POSTGRES_PASSWORD=fde_dev_password \
    POSTGRES_DB=fde_studio

COPY postgres/postgresql.conf /etc/postgresql/postgresql.conf
COPY migrations/ /docker-entrypoint-initdb.d/

CMD ["postgres", "-c", "config_file=/etc/postgresql/postgresql.conf"]
