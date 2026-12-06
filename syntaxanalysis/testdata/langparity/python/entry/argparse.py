import argparse


def main():
    parser = argparse.ArgumentParser(prog="tool")
    commands = parser.add_subparsers(dest="command")
    commands.add_parser("init", help="create a project")
    commands.add_parser(EXTRA_COMMAND)
    return parser.parse_args()


if __name__ == "__main__":
    main()
