export function clean(value) {
  const trimmed = value.trim();
  if (trimmed === "") {
    return "guest";
  }
  return trimmed;
}
