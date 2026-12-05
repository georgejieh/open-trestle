from flask import Flask

app = Flask(__name__)


@app.route("/")
def index():
    return "home"


@app.get("/users/<int:user_id>")
def show_user(user_id):
    return str(user_id)


@app.post(f"/users/{PREFIX}")
def create_user():
    return "created"
