import Router from "koa-router";

export const router = new Router();

router.put("/settings", saveSettings);
