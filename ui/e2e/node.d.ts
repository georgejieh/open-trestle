// The parts of Node.js that the checks use.
declare module "node:fs" {
  export function existsSync(path: string): boolean;
}

declare const process: {
  env: Record<string, string | undefined>;
  platform: string;
};
