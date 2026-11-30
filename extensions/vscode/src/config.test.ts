import { describe, expect, it } from "vitest";
import { childEnvironment, shellCommand, validExecutable } from "./config";
describe("settings", () => {
  it("accepts a command name or an absolute path only", () => {
    expect(validExecutable("trestle")).toBe(true);
    expect(validExecutable("/usr/local/bin/trestle")).toBe(true);
    for (const value of ["", "./workspace/trestle", "trestle --x", "a\nb", 1])
      expect(validExecutable(value)).toBe(false);
  });
  it("passes only the allowlisted environment", () => {
    const environment = childEnvironment({
      PATH: "/usr/bin",
      HOME: "/home/operator",
      APPDATA: "C:\\Users\\o\\AppData\\Roaming",
      XDG_CONFIG_HOME: "/config",
      OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD: "key",
      OPEN_TRESTLE_API_TOKEN: "x".repeat(32),
      OPEN_TRESTLE_GITHUB_API_TOKEN: "do-not-forward",
      AWS_SECRET_ACCESS_KEY: "do-not-forward",
      NO_COLOR: "0",
    });
    expect(environment).toEqual({
      PATH: "/usr/bin",
      HOME: "/home/operator",
      APPDATA: "C:\\Users\\o\\AppData\\Roaming",
      XDG_CONFIG_HOME: "/config",
      OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD: "key",
      NO_COLOR: "1",
    });
  });
});
describe("shellCommand", () => {
  it("quotes for POSIX shells", () => {
    expect(
      shellCommand("/bin/bash", "/opt/a b/it's;rm -rf x/trestle", ["init"]),
    ).toBe("'/opt/a b/it'\\''s;rm -rf x/trestle' 'init'");
    expect(shellCommand("/usr/bin/zsh", "$(x)", ["init"])).toBe(
      "'$(x)' 'init'",
    );
  });
  it("quotes for PowerShell", () => {
    expect(
      shellCommand("C:\\p\\pwsh.exe", "C:\\Users\\A B\\it's\\trestle.exe", [
        "init",
      ]),
    ).toBe("& 'C:\\Users\\A B\\it''s\\trestle.exe' 'init'");
    expect(shellCommand("powershell.exe", "a\u2019;b", ["init"])).toBe(
      "& 'a\u2019\u2019;b' 'init'",
    );
  });
  it("quotes for cmd and refuses a double quote or a percent sign", () => {
    expect(
      shellCommand("C:\\Windows\\System32\\cmd.exe", "C:\\A B\\trestle.exe", [
        "init",
      ]),
    ).toBe('"C:\\A B\\trestle.exe" "init"');
    expect(
      shellCommand("cmd.exe", 'C:\\a"&calc\\t.exe', ["init"]),
    ).toBeUndefined();
    expect(
      shellCommand("cmd.exe", "C:\\%USERNAME%\\t.exe", ["init"]),
    ).toBeUndefined();
  });
  it("quotes for fish", () => {
    expect(shellCommand("/usr/bin/fish", "/a'b\\c", ["init"])).toBe(
      "'/a\\'b\\\\c' 'init'",
    );
  });
});
