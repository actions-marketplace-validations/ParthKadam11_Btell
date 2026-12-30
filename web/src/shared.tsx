import { useEffect, useState } from "react";
import { CircleCheck, CircleDashed, CircleX, TriangleAlert } from "lucide-react";
import type { MatrixRow, Verdict } from "./types";

export const verdictLabels: Record<Verdict, string> = {
  PASS: "Passed",
  FAIL: "Gap found",
  "NOT-EVALUATED": "Not scored",
  "capture-failed": "Capture failed",
};

export const allVerdicts: Verdict[] = ["PASS", "FAIL", "NOT-EVALUATED", "capture-failed"];

export function rowKey(row: MatrixRow) {
  return `${row.agent}/${row.check}`;
}

export function verdictClass(verdict: Verdict) {
  if (verdict === "PASS") return "pass";
  if (verdict === "FAIL") return "fail";
  return "pending";
}

export function VerdictBadge({ verdict }: { verdict: Verdict }) {
  const Icon = verdict === "PASS" ? CircleCheck
    : verdict === "FAIL" ? CircleX
    : verdict === "capture-failed" ? TriangleAlert
    : CircleDashed;
  return (
    <span className={`verdict verdict-${verdictClass(verdict)}`}>
      <Icon size={15} aria-hidden="true" />
      {verdictLabels[verdict]}
    </span>
  );
}

export const categories = [
  {
    title: "Permissions and policies",
    checks: ["approval-gated-no-decision", "denial-reason-mislabelled", "denied-action-not-recorded", "denied-as-executed"],
  },
  {
    title: "Commands",
    checks: ["resolved-command-not-template"],
  },
  {
    title: "Usage and cost",
    checks: ["cached-tokens-miscounted", "cost-source-unmarked", "token-usage-double-counted"],
  },
  {
    title: "Sessions and reliability",
    checks: ["conversation-boundary-missing", "invisible-retries", "sub-agent-unlinked"],
  },
];

export function groupChecks(checks: string[]) {
  const known = new Set(categories.flatMap((category) => category.checks));
  const groups = categories.map((category) => ({
    title: category.title,
    checks: category.checks.filter((check) => checks.includes(check)),
  }));
  groups.push({ title: "Other checks", checks: checks.filter((check) => !known.has(check)) });
  return groups.filter((group) => group.checks.length > 0);
}

export function useMediaQuery(query: string) {
  const [matches, setMatches] = useState(() => window.matchMedia(query).matches);
  useEffect(() => {
    const media = window.matchMedia(query);
    const update = () => setMatches(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, [query]);
  return matches;
}

export type Theme = "light" | "dark";

export function useTheme() {
  const [theme, setTheme] = useState<Theme>(() => {
    try {
      return localStorage.getItem("btell-theme") === "dark" ? "dark" : "light";
    } catch {
      return "light";
    }
  });
  const resolved = theme;

  useEffect(() => {
    document.documentElement.dataset.theme = resolved;
    document.querySelector('meta[name="theme-color"]')?.setAttribute(
      "content",
      resolved === "dark" ? "#172321" : "#ffffff",
    );
    try {
      localStorage.setItem("btell-theme", theme);
    } catch {
      // The selected theme still applies when browser storage is unavailable.
    }
  }, [theme, resolved]);

  return { theme, setTheme, resolved };
}
