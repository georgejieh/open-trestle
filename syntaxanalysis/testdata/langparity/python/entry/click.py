import click


@click.group()
def cli():
    pass


@cli.command("serve")
@click.option("--port", default=8000)
def serve(port):
    click.echo(port)


@cli.command(name=COMMAND_NAME)
def sync():
    pass


@cli.command()
def status():
    pass
