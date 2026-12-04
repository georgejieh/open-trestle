from fastapi import FastAPI

app = FastAPI()


@app.get("/items/{item_id}")
async def read_item(item_id: int):
    return {"item_id": item_id}


@app.api_route("/health", methods=["GET", "HEAD"])
async def health():
    return {}
