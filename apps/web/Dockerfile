FROM node:22-alpine@sha256:c610fcdfb1d5b4740dd70c284ed3cb16bb857e0f7166196e36a5501df7a3aa32 AS build
WORKDIR /app
COPY package.json ./
COPY index.html ./
COPY src ./src
COPY scripts ./scripts
RUN node scripts/build.mjs

FROM node:22-alpine@sha256:c610fcdfb1d5b4740dd70c284ed3cb16bb857e0f7166196e36a5501df7a3aa32
WORKDIR /app
COPY --from=build /app/dist ./dist
COPY scripts/server.mjs ./scripts/server.mjs
COPY scripts/secure-server.mjs ./scripts/secure-server.mjs
COPY scripts/auth.mjs ./scripts/auth.mjs
USER node
ENV PORT=3000
EXPOSE 3000
CMD ["node", "scripts/server.mjs"]
