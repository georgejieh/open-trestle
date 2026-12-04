import express, { Request, Response } from "express";

const app = express();

app.get("/orders/:id", (req: Request, res: Response) => {
  res.json({ id: req.params.id });
});
app.patch(ordersPath, async (req: Request, res: Response) => {
  res.end();
});

export default app;
