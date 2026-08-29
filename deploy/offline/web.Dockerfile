FROM token-passport-web:latest
WORKDIR /app
COPY apps/web/dist ./dist
COPY apps/web/scripts ./scripts
USER node
