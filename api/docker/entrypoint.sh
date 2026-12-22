#!/bin/sh
set -e
if [ -z "$APP_KEY" ]; then
  export APP_KEY="base64:$(head -c 32 /dev/urandom | base64)"
fi

if [ "$APP_ENV" = "local" ]; then
  # Dev: code is bind-mounted, so vendor/ lands on the host for the IDE.
  mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs bootstrap/cache
  composer install --no-interaction --prefer-dist
  php artisan config:clear
fi

# Postgres may still be starting even after its healthcheck passes once.
for i in $(seq 1 30); do
  php artisan migrate --force && break
  echo "waiting for the database ($i)"; sleep 2
done
php artisan db:seed --force

if [ "$APP_ENV" != "local" ]; then
  php artisan config:cache
fi
exec php artisan serve --host=0.0.0.0 --port=8000 --no-reload
