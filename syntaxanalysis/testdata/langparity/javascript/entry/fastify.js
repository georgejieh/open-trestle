async function routes(fastify) {
  fastify.get("/health", async () => ({ ok: true }));
  fastify.post("/orders", createOrder);
}

module.exports = routes;
