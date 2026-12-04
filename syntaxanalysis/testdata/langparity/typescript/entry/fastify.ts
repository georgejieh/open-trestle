import Fastify from "fastify";

const server = Fastify();

server.get("/ping", async () => "pong");
server.all("/proxy/*", forward);
