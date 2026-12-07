#!/bin/bash
set -e

PGPASSWORD=$POSTGRESQL_PASSWORD psql -v -U "$POSTGRESQL_USERNAME" --dbname "$POSTGRESQL_DATABASE"  <<-EOSQL
    create user test superuser password '123';
EOSQL
