const express = require("express");

const app = express();
const router = express.Router();

app.get("/", (req, res) => res.send("home"));
router.post("/users/:id", authenticate, updateUser);
app.all("*", notFound);
app.get(`/files/${root}`, serveFile);
router.delete(routePath, function remove(req, res) {
  res.end();
});
app.listen(3000, () => {});
cache.get("key", fallback);

module.exports = router;
