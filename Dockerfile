FROM node:24-alpine AS assets
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY vite.config.js ./
COPY resources/js ./resources/js
RUN npm run build

FROM php:8.5-fpm-trixie AS base

RUN apt-get update && apt-get install -y --no-install-recommends git unzip libonig-dev \
    && docker-php-ext-install pdo_mysql pcntl mbstring opcache \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=composer:2 /usr/bin/composer /usr/bin/composer
COPY composer.json composer.lock ./
RUN composer install --no-dev --prefer-dist --no-interaction --no-progress --no-scripts --no-autoloader
COPY . .
COPY --from=assets /app/public/build /app/public/build
RUN composer dump-autoload --no-dev --optimize --no-interaction \
    && install -d -o www-data -g www-data /var/lib/merge-pipeline/repositories /var/www/.local/share/opencode \
    && chown -R www-data:www-data /app/storage /app/bootstrap/cache /var/www/.local

FROM base AS worker
ARG OPENCODE_VERSION=2.3.0
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
    && curl -fsSLo /tmp/install-opencode https://opencode.ai/v2/install \
    && bash /tmp/install-opencode --version "${OPENCODE_VERSION}" --no-modify-path \
    && install -m 755 /root/.opencode/bin/opencode /usr/local/bin/opencode \
    && rm -f /tmp/install-opencode && rm -rf /var/lib/apt/lists/*
ENV HOME=/var/www
USER www-data

FROM nginx:stable-alpine AS proxy
COPY .docker/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=base /app/public /app/public

FROM base AS web
ENV HOME=/var/www
USER www-data
