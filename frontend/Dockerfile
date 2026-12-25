# Production-like image of the frontend, used by "docker compose" (production
# itself runs on Vercel). Three stages: only the last one is shipped.

FROM node:22-alpine AS deps
WORKDIR /app
# Only these two files: the layer is reused until a dependency changes.
COPY package.json package-lock.json ./
RUN npm ci

FROM node:22-alpine AS build
WORKDIR /app
ENV NEXT_TELEMETRY_DISABLED=1
# Where /api/* goes. It is read now, at build time, and written into the app:
# changing it later needs a new image.
ARG BACKEND_URL=http://api:8080
ENV BACKEND_URL=$BACKEND_URL
# Makes Next.js write a small self-contained server (see next.config.ts).
ENV NEXT_OUTPUT=standalone
COPY --from=deps /app/node_modules ./node_modules
COPY . .
RUN npm run build

FROM node:22-alpine
WORKDIR /app
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 HOSTNAME=0.0.0.0 PORT=3000
# The server holds only the packages it uses. Public files and the built
# assets are not part of it and must be copied next to it.
COPY --from=build /app/.next/standalone ./
COPY --from=build /app/.next/static ./.next/static
COPY --from=build /app/public ./public
# The "node" user of the base image: not root.
USER node
EXPOSE 3000
CMD ["node", "server.js"]
