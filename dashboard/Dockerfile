# Development: the code is bind-mounted to /app (docker-compose.override.yml),
# npm install runs at start and writes node_modules/ to the host.
FROM node:22-alpine AS dev
WORKDIR /app
ENV NEXT_TELEMETRY_DISABLED=1 WATCHPACK_POLLING=true
EXPOSE 3000
CMD ["sh", "-c", "npm install --no-save --no-audit --no-fund && exec npx next dev -H 0.0.0.0 -p 3000"]

FROM node:22-alpine AS build
WORKDIR /app
ENV NEXT_TELEMETRY_DISABLED=1
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

# Production (last stage, default target).
FROM node:22-alpine
WORKDIR /app
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 PORT=3000 HOSTNAME=0.0.0.0
COPY --from=build /app/.next/standalone ./
COPY --from=build /app/.next/static ./.next/static
EXPOSE 3000
CMD ["node", "server.js"]
