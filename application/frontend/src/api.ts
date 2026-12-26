// The linked device of the person who signed in, as GET /api/v1/devices/mine returns it
export type Device = {
  connected: boolean;
  phone: string;
  qr_code: string;
  mcp_url: string;
  missing_lists: string[];
  write_allowed: boolean;
  account_taken: boolean;
  last_sync: string | null;
};

// Sends a request to the API and returns the JSON answer, or nothing for an empty answer. An error answer throws with its text.
export async function request<Answer = void>(path: string, method = "GET", body?: unknown): Promise<Answer> {
  // A body goes as JSON
  let init: RequestInit = { method };
  if (body !== undefined) {
    init = { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  }

  // A redirect is the sign-in of the sign-in proxy after the session ended, which only a reload of the page can follow
  const response = await fetch(path, { ...init, redirect: "manual" });
  if (response.type === "opaqueredirect") {
    window.location.reload();
    throw new Error("The sign-in ended, the page loads again");
  }

  // The server answers an error with its text
  if (!response.ok) {
    throw new Error(await response.text());
  }

  // An action answers with no body
  if (response.status === 204 || response.status === 202) {
    return undefined as Answer;
  }
  return response.json();
}
