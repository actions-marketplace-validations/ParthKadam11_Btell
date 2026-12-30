export type Verdict = "PASS" | "FAIL" | "NOT-EVALUATED" | "capture-failed";

export type Evidence = {
  span_id?: string;
  span_name?: string;
  record_kind?: string;
  missing_attributes?: string[];
  expected: string;
  observed: string;
  excerpt?: string;
  note?: string;
};

export type MatrixRow = {
  agent: string;
  agent_version?: string;
  check: string;
  verdict: Verdict;
  capture?: string;
  reason?: string;
  evidence?: Evidence;
  fix?: string;
  reproduce?: string;
};

export type OwnFile = { path: string; text: string };
export type OwnResult = {
  check: string;
  verdict: Verdict;
  evidence: Evidence;
  fix?: string;
  capture?: string;
};
