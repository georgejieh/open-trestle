export function clean(value: string): string {
  const trimmed = value.trim();
  return trimmed;
}

export function Name(props: { value: string }) {
  return <b>{clean(props.value)}</b>;
}
