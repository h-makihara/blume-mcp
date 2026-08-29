FROM node:22.23.2-bookworm-slim AS build

ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0
WORKDIR /workspace

RUN corepack enable

COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY blume-runtime/package.json blume-runtime/package.json
RUN corepack pnpm install --frozen-lockfile

COPY blume-runtime blume-runtime
COPY docs docs

ARG DOCS_INSTANCE
ARG DOCS_TITLE
ARG DOCS_DESCRIPTION
ARG SITE_URL
RUN DOCS_INSTANCE="$DOCS_INSTANCE" \
    DOCS_TITLE="$DOCS_TITLE" \
    DOCS_DESCRIPTION="$DOCS_DESCRIPTION" \
    SITE_URL="$SITE_URL" \
    corepack pnpm --dir blume-runtime build
RUN corepack pnpm --filter @blume-mcp/runtime deploy --legacy --prod /app

FROM node:22.23.2-bookworm-slim

ENV HOST=0.0.0.0 \
    NODE_ENV=production \
    PORT=4321
WORKDIR /app

COPY --from=build --chown=node:node /app/node_modules ./node_modules
COPY --from=build --chown=node:node /workspace/blume-runtime/dist ./dist
COPY --from=build --chown=node:node /workspace/blume-runtime/package.json ./package.json

USER node
EXPOSE 4321

CMD ["node", "dist/server/entry.mjs"]
