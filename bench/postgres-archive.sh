#!/bin/bash
# PostgreSQL with a synchronous standby and a continuous archive, for B25. The
# archive is a volume of its own, as another machine would be.
#
#   bench/postgres-archive.sh up       starts both servers, prints the DSN
#   bench/postgres-archive.sh backup   a copy of all files into the archive
#   bench/postgres-archive.sh flush    waits until the archive has everything
#   bench/postgres-archive.sh lose     both servers are gone, with their disks
#   bench/postgres-archive.sh restore  new servers from the archive, prints the DSN
#   bench/postgres-archive.sh down     removes all of it
set -euo pipefail
image=postgres:18.7 a=seki-b25-a b=seki-b25-b archive=seki-b25-archive
data=/var/lib/postgresql/data
sql() { docker exec -u postgres $a psql -h 127.0.0.1 -v ON_ERROR_STOP=1 -Atqc "$1"; }
ready() { until docker exec $a pg_isready -q -h 127.0.0.1; do sleep 0.1; done; }
serve() { # the script that prepares the folder of the primary
  docker run -d --name $a --network $archive -p 127.0.0.1:15433:5432 -v $archive:/archive -u postgres -e PGDATA=$data --entrypoint bash $image -c "$1
    exec postgres -c listen_addresses='*' -c archive_mode=on -c archive_timeout=60 -c max_connections=100 \
      -c archive_command='test ! -f /archive/wal/%f && cp %p /archive/wal/.%f && sync /archive/wal/.%f && mv /archive/wal/.%f /archive/wal/%f'" > /dev/null
  ready
}
standby() {
  docker run -d --name $b --network $archive -u postgres --entrypoint bash $image -c "
    pg_basebackup -h $a -U postgres -D $data -R -c fast && exec postgres -D $data" > /dev/null
  sql "ALTER SYSTEM SET synchronous_standby_names = '*'" > /dev/null; sql "SELECT pg_reload_conf()" > /dev/null
  until [ "$(sql "SELECT count(*) FROM pg_stat_replication WHERE sync_state = 'sync'")" = 1 ]; do sleep 0.1; done
  echo "postgres://postgres@127.0.0.1:15433/postgres?sslmode=disable"
}
case "${1:-}" in
up)
  docker network create $archive > /dev/null; docker volume create $archive > /dev/null
  docker run --rm -v $archive:/archive $image install -d -o postgres -g postgres /archive /archive/wal
  serve "initdb -A trust > /dev/null; echo 'host all all all trust
host replication all all trust' >> $data/pg_hba.conf"
  standby ;;
backup) docker exec -u postgres $a bash -c 'rm -rf /archive/base; pg_basebackup -h 127.0.0.1 -D /archive/base -X none -c fast 2> /dev/null' ;;
flush)
  last=$(sql "SELECT pg_walfile_name(pg_switch_wal())")
  until docker exec $a test -f "/archive/wal/$last"; do sleep 0.1; done ;;
lose) docker rm -f -v $a $b > /dev/null ;;
restore)
  # The archive of the new servers goes on where the old one ended.
  serve "cp -r /archive/base $data; chmod 700 $data; rm -f $data/standby.signal; touch $data/recovery.signal
    sed -i /synchronous_standby_names/d $data/postgresql.auto.conf
    echo \"restore_command = 'cp /archive/wal/%f %p'\" >> $data/postgresql.auto.conf"
  until [ "$(sql 'SELECT pg_is_in_recovery()')" = f ]; do sleep 0.1; done
  standby ;;
down) docker rm -f -v $a $b > /dev/null 2>&1 || true; docker volume rm $archive > /dev/null; docker network rm $archive > /dev/null ;;
*) sed -n '2,13p' "$0"; exit 1 ;;
esac
