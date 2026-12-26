import { Button, Container, Stack, Text, Title } from "@mantine/core";
import { useMutation } from "@tanstack/react-query";

import { request } from "../api";

// The host that gets the code, from the signed request, so that the person sees who asks before they allow it
function redirectHost(authorization: string): string {
  // The payload of the token is base64url JSON, and the server checks the signature when the person allows
  const payload = authorization.split(".")[1] ?? "";
  const claims = JSON.parse(atob(payload.replace(/-/g, "+").replace(/_/g, "/")));
  return new URL(claims.redirect_uri).host;
}

// The page that the connector of an assistant opens to sign in. The sign-in proxy signed the person in already.
export function Authorize({ authorization }: { authorization: string }) {
  // The server gives the address of the assistant with the code for the person who signed in
  const allow = useMutation({
    mutationFn: () => request<{ redirect_address: string }>("/api/v1/authorizations", "POST", { authorization }),
    onSuccess: (answer) => window.location.assign(answer.redirect_address),
  });

  return (
    <Container size={420} py="xl">
      <Stack>
        <Title order={2}>Connect your assistant to WhatsApp MCP</Title>
        <Text c="dimmed">An assistant asks to read your WhatsApp chats, and to send messages for you when you allow write access.</Text>
        <Text>
          The access goes to <b>{redirectHost(authorization)}</b>. Allow it only when you started this from Claude, ChatGPT or Gemini.
        </Text>
        <Button onClick={() => allow.mutate()} loading={allow.isPending}>
          Allow
        </Button>
      </Stack>
    </Container>
  );
}
