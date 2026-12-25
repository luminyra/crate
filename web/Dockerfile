# The console as an nginx image. WARD_ISSUER is ward's issuer, where
# operators sign in, CRATE_CONSOLE_APP the ID of the console's app there,
# which is console.app in crate's configuration, and CRATE_SERVER where crate's
# HTTP API is: an address, or / for the console's own origin behind one reverse
# proxy. CRATE_FILES, optional, is where files are served from, so that images
# show in the console: the origins of the storage and of imgproxy, with a space
# between them. Build from this directory:
#
#	docker build -t crate-console .
#	docker run -p 8080:80 -e WARD_ISSUER=https://auth.example.com \
#	  -e CRATE_CONSOLE_APP=... -e CRATE_SERVER=https://crate-admin.example.com \
#	  -e CRATE_FILES="https://files.s3.eu-central-1.amazonaws.com https://img.example.com" crate-console
FROM node:24-alpine AS build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY patches ./patches
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM nginx:1.29-alpine
COPY deploy/nginx.conf.template /etc/nginx/templates/default.conf.template
COPY deploy/config.envsh /docker-entrypoint.d/10-crate-config.envsh
COPY --from=build /src/dist /usr/share/nginx/html
