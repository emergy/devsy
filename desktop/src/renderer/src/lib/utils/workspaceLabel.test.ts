import { describe, expect, it } from "vitest"
import type { Workspace } from "$lib/types/index.js"
import { foldLabel } from "$shared/workspace-presentation.js"
import {
  canonicalSshHost,
  findAliasConflict,
  findLabelConflict,
  preferredSshHost,
  workspaceLabel,
  workspaceMatchesQuery,
} from "./workspaceLabel.js"

const plain: Workspace = { id: "backend" }
const labeled: Workspace = {
  id: "api",
  uid: "u1",
  displayName: "Payments API",
  sshHostAlias: "pay",
}
const platform: Workspace = {
  id: "plat",
  pro: { displayName: "Team Workspace" },
  sshHostAlias: "ignored",
}

describe("workspaceLabel", () => {
  it("falls back to the ID for old payloads", () => {
    expect(workspaceLabel(plain)).toBe("backend")
  })

  it("prefers the display name", () => {
    expect(workspaceLabel(labeled)).toBe("Payments API")
  })

  it("uses the platform display name when no local label is set", () => {
    expect(workspaceLabel(platform)).toBe("Team Workspace")
  })

  it("prefers the platform name over a local label", () => {
    expect(workspaceLabel({ ...platform, displayName: "Local" })).toBe(
      "Team Workspace",
    )
  })

  it("ignores blank labels", () => {
    expect(workspaceLabel({ id: "x", displayName: "   " })).toBe("x")
    expect(workspaceLabel({ id: "x", pro: { displayName: "" } })).toBe("x")
  })
})

describe("ssh hosts", () => {
  it("defaults to the canonical host", () => {
    expect(canonicalSshHost(plain)).toBe("backend.default.devsy")
    expect(preferredSshHost(plain)).toBe("backend.default.devsy")
  })

  it("uses the alias as the preferred host", () => {
    expect(canonicalSshHost(labeled)).toBe("api.default.devsy")
    expect(preferredSshHost(labeled)).toBe("pay.default.devsy")
  })

  it("honors backend-provided hosts", () => {
    expect(
      preferredSshHost({
        id: "a",
        preferredSSHHost: "x.default.devsy",
        canonicalSSHHost: "a.default.devsy",
      }),
    ).toBe("x.default.devsy")
  })

  it("always uses the canonical host for platform workspaces", () => {
    expect(preferredSshHost(platform)).toBe("plat.default.devsy")
  })
})

describe("context-scoped SSH hosts", () => {
  const local: Workspace = {
    id: "nginx",
    context: "local",
    sshHostAlias: "editor",
  }
  const remote: Workspace = {
    id: "nginx",
    context: "k3s",
    sshHostAlias: "editor",
  }

  it("keeps one project's Docker and Kubernetes hosts distinct", () => {
    expect(canonicalSshHost(local)).toBe("nginx.local.devsy")
    expect(canonicalSshHost(remote)).toBe("nginx.k3s.devsy")
    expect(preferredSshHost(local)).toBe("editor.local.devsy")
    expect(preferredSshHost(remote)).toBe("editor.k3s.devsy")
  })

  it("allows matching aliases in other contexts but detects collisions in its own", () => {
    expect(
      findAliasConflict("editor", [remote], "other", "local"),
    ).toBeUndefined()
    expect(findAliasConflict("editor", [local, remote], "other", "local")).toBe(
      local,
    )
    expect(findAliasConflict("nginx", [local, remote], "other", "k3s")).toBe(
      remote,
    )
  })
})

describe("workspaceMatchesQuery", () => {
  it.each([
    ["", true],
    ["payments", true],
    ["API", true],
    ["pay.default.devsy", true],
    ["pay", true],
    ["api.default.devsy", true],
    ["nothing", false],
  ])("matches %j -> %s", (query, expected) => {
    expect(workspaceMatchesQuery(labeled, query)).toBe(expected)
  })
})

describe("conflict detection", () => {
  const all = [plain, labeled, platform]

  it("detects duplicate labels case-insensitively against labels and IDs", () => {
    expect(findLabelConflict("payments api", all, "backend")?.id).toBe("api")
    expect(findLabelConflict("Backend", all, "other")?.id).toBe("backend")
    expect(findLabelConflict("Team workspace", all, "other")?.id).toBe("plat")
  })

  it("folds labels like the backend so sharp s matches SS", () => {
    const german: Workspace = { id: "de", displayName: "Stra\u00dfe" }
    expect(findLabelConflict("STRASSE", [german], "other")?.id).toBe("de")
    expect(findLabelConflict("stra\u00dfe", [german], "other")?.id).toBe("de")
  })

  it("keeps dotless i distinct from i", () => {
    const dotless: Workspace = { id: "tr", displayName: "\u0131stanbul" }
    expect(findLabelConflict("istanbul", [dotless], "other")).toBeUndefined()
    expect(findLabelConflict("ISTANBUL", [dotless], "other")).toBeUndefined()
    expect(findLabelConflict("\u0131STANBUL", [dotless], "other")?.id).toBe(
      "tr",
    )
  })

  it("treats composed and decomposed accents as the same label", () => {
    const accented: Workspace = { id: "fr", displayName: "Caf\u00e9" }
    expect(findLabelConflict("Cafe\u0301", [accented], "other")?.id).toBe("fr")
  })

  it("ignores the workspace being edited", () => {
    expect(findLabelConflict("Payments API", all, "api")).toBeUndefined()
  })

  it("detects alias collisions with canonical and preferred hosts", () => {
    expect(findAliasConflict("pay", all, "backend")?.id).toBe("api")
    expect(findAliasConflict("API", all, "backend")?.id).toBe("api")
    expect(findAliasConflict("fresh", all, "backend")).toBeUndefined()
    expect(findAliasConflict("pay", all, "api")).toBeUndefined()
  })
})

describe("foldLabel", () => {
  it("keeps dotless i distinct from i", () => {
    expect(foldLabel("\u0131")).toBe("\u0131")
    expect(foldLabel("\u0131")).not.toBe(foldLabel("i"))
    expect(foldLabel("I")).toBe("i")
  })

  it("folds each segment around dotless i separately", () => {
    expect(foldLabel("A\u0131B")).toBe("a\u0131b")
    expect(foldLabel("Stra\u00dfe\u0131Stra\u00dfe")).toBe(
      "strasse\u0131strasse",
    )
  })

  it("folds sharp s to ss", () => {
    expect(foldLabel("Stra\u00dfe")).toBe(foldLabel("STRASSE"))
  })
})
