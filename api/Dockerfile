FROM php:8.5-cli-alpine AS base
COPY --from=mlocati/php-extension-installer /usr/bin/install-php-extensions /usr/local/bin/
RUN install-php-extensions pdo_pgsql pcntl
COPY --from=composer:2 /usr/bin/composer /usr/bin/composer
WORKDIR /app
# artisan serve with several PHP workers: each in-flight search holds one while it waits
# (BLPOP). Production would use Octane/FrankenPHP or the async mode (README).
ENV PHP_CLI_SERVER_WORKERS=16
EXPOSE 8000
ENTRYPOINT ["sh", "docker/entrypoint.sh"]

# Development: the code is bind-mounted to /app (docker-compose.override.yml),
# composer install runs at start and writes vendor/ to the host.
FROM base AS dev
RUN install-php-extensions xdebug
COPY docker/xdebug.ini /usr/local/etc/php/conf.d/zz-xdebug.ini

# Production: code and dependencies are baked into the image. Keep this stage last,
# so a plain `docker build` produces it.
FROM base AS prod
COPY composer.json composer.lock ./
RUN composer install --no-dev --no-scripts --no-autoloader --no-interaction --prefer-dist
COPY . .
RUN rm -f .env && composer dump-autoload --optimize --no-dev \
 && mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs bootstrap/cache
