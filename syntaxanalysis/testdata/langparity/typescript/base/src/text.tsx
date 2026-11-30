export function clean(value: string): string {
  const trimmed = value.trim();
  if (trimmed === "") {
    return "guest";
  }
  return trimmed;
}

export function Name(props: { value: string }) {
  return <b>{clean(props.value)}</b>;
}
