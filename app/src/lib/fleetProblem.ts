/** Stable backend problem codes -> friendly translation keys. */
export function fleetProblemKey(problem?: string): string {
  switch (problem) {
    case "address_changed":
      return "fleet.problemAddressChanged";
    case "wrong_password":
      return "fleet.problemWrongPassword";
    case "rpcd":
      return "fleet.problemRpcd";
    case "timeout":
      return "fleet.problemTimeout";
    case "old_panel":
      return "fleet.problemOldPanel";
    case "http_error":
      return "fleet.problemHttpError";
    default:
      return "fleet.problemUnreachable";
  }
}
