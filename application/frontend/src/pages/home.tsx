import { Accordion, Alert, Anchor, Button, CheckIcon, CloseIcon, Code, Container, Group, Image, Kbd, List, Loader, Modal, Stack, Switch, Text, Title } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { notifications } from "@mantine/notifications";
import { useMutation, useQuery } from "@tanstack/react-query";
import QRCode from "qrcode";
import { type ReactNode } from "react";

import { type Device, request } from "../api";

// How often the page reads the device, so that a new QR code and the pairing show without a refresh
const DEVICE_REFRESH_MILLISECONDS = 3000;

// The steps of each part of the page that only explains
const guides = (address: string): Record<string, ReactNode[]> => ({
  "Onboarding: Claude": [
    <>Open <Anchor href="https://claude.ai/customize/connectors" target="_blank">claude.ai/customize/connectors</Anchor>.</>,
    <>Click <Kbd>Add</Kbd> &gt; <Kbd>Add custom connector</Kbd>.</>,
    <>Paste this address and click <Kbd>Add</Kbd>. <Code block>{address}</Code></>,
    <>Click <Kbd>Connect</Kbd> &gt; <Kbd>Allow</Kbd>.</>,
  ],
  "Onboarding: ChatGPT": [
    <>Open <Anchor href="https://chatgpt.com/plugins" target="_blank">chatgpt.com/plugins</Anchor>.</>,
    <>Click <Kbd>+</Kbd> &gt; <Kbd>Add custom MCP server</Kbd>.</>,
    <>Name it WhatsApp, and paste this address as the Server URL. <Code block>{address}</Code></>,
    <>Choose <Kbd>OAuth</Kbd>, and click <Kbd>Create as a plugin</Kbd>.</>,
    <>Install the plugin &gt; <Kbd>Allow</Kbd>.</>,
  ],
  "Onboarding: Gemini": [
    <>Open <Anchor href="https://gemini.google.com/customize/connectors" target="_blank">gemini.google.com/customize/connectors</Anchor>.</>,
    <>Click <Kbd>Custom</Kbd>.</>,
    <>Paste this address as the MCP server URL, and click <Kbd>Next</Kbd>. <Code block>{address}</Code></>,
    <>Click <Kbd>Authorize</Kbd> &gt; <Kbd>Allow</Kbd>.</>,
  ],
});

// The lists of the rules, with what each one does
const LISTS = {
  "Read-allow": "When it has chats, your assistant sees only these chats.",
  "Read-deny": "Your assistant never sees these chats.",
  "Write-allow": "When it has chats, your assistant writes only to these chats.",
  "Write-deny": "Your assistant reads these chats, but never writes to them.",
};

// The home page: the setup of WhatsApp, the steps of each assistant and the way out. Only the setup is open at first.
export function Home() {
  const { data: device, error } = useQuery({
    queryKey: ["device"],
    queryFn: () => request<Device>("/api/v1/devices/mine"),
    refetchInterval: DEVICE_REFRESH_MILLISECONDS,
  });
  const disconnect = useMutation({ mutationFn: () => request("/api/v1/devices/mine", "DELETE") });

  // A failure shows in the page
  if (error) {
    return <Alert color="red">{error.message}</Alert>;
  }

  // The first read
  if (!device) {
    return <Loader />;
  }

  return (
    <Container size="xs" py="xl">
      <Title order={2} mb="md">
        WhatsApp MCP
      </Title>
      <Accordion variant="separated" defaultValue="WhatsApp Setup">
        <Accordion.Item value="WhatsApp Setup">
          <Accordion.Control>WhatsApp Setup</Accordion.Control>
          <Accordion.Panel>{device.phone ? <Setup device={device} /> : <Pairing code={device.qr_code} taken={device.account_taken} />}</Accordion.Panel>
        </Accordion.Item>
        {Object.entries(guides(device.mcp_url)).map(([title, steps]) => (
          <Accordion.Item key={title} value={title}>
            <Accordion.Control>{title}</Accordion.Control>
            <Accordion.Panel>
              <Steps steps={steps} />
            </Accordion.Panel>
          </Accordion.Item>
        ))}
        <Accordion.Item value="Offboarding">
          <Accordion.Control>Offboarding</Accordion.Control>
          <Accordion.Panel>
            <Text mb="md">This unlinks WhatsApp and deletes your messages from this server. Then remove the connector in your assistant.</Text>
            <Button variant="light" color="red" onClick={() => disconnect.mutate()} loading={disconnect.isPending} disabled={!device.phone}>
              Disconnect
            </Button>
          </Accordion.Panel>
        </Accordion.Item>
      </Accordion>
    </Container>
  );
}

// A numbered list of steps
function Steps({ steps }: { steps: ReactNode[] }) {
  return (
    <List type="ordered">
      {steps.map((step, index) => (
        <List.Item key={index}>{step}</List.Item>
      ))}
    </List>
  );
}

// The pairing QR code, which the phone scans. WhatsApp gives the first code a few seconds after the start of the connection.
function Pairing({ code, taken }: { code: string; taken: boolean }) {
  const { data: image } = useQuery({ queryKey: ["qr-code", code], queryFn: () => QRCode.toDataURL(code), enabled: code !== "" });

  return (
    <Stack>
      {taken && <Alert color="red">Another person already linked this phone number. They must disconnect it first.</Alert>}
      <Steps
        steps={[
          "Open WhatsApp on your phone.",
          <>Go to <Kbd>Settings</Kbd> &gt; <Kbd>Linked devices</Kbd> &gt; <Kbd>Link a device</Kbd>.</>,
          "Scan this code. It changes about every 20 seconds.",
        ]}
      />
      {image ? <Image src={image} alt="Pairing QR code" w={280} /> : <Loader />}
    </Stack>
  );
}

// The linked phone, the write access, the test message and the lists. The write access asks before it turns on, and turns off at once.
function Setup({ device }: { device: Device }) {
  const [asks, { open, close }] = useDisclosure();
  const access = useMutation({
    mutationFn: (allowed: boolean) => request("/api/v1/devices/mine", "PATCH", { write_allowed: allowed }),
    onSettled: close,
  });
  const test = useMutation({
    mutationFn: () => request("/api/v1/devices/mine/test", "POST"),
    onSuccess: () => notifications.show({ color: "green", message: "Look for the test message in your own chat." }),
  });
  const create = useMutation({ mutationFn: (name: string) => request("/api/v1/lists", "POST", { name }) });

  return (
    <Stack>
      <Text>
        WhatsApp {device.phone} is linked{device.connected ? "" : ", and the connection is down now"}.
      </Text>
      {device.last_sync && <Text>Last sync: {new Date(device.last_sync).toLocaleString()}</Text>}
      <Group justify="space-between" wrap="nowrap">
        <Switch
          label="Write access"
          description="Your assistant can send messages for you."
          checked={device.write_allowed}
          disabled={access.isPending}
          onChange={() => (device.write_allowed ? access.mutate(false) : open())}
        />
        {device.connected && (
          <Button variant="default" flex="none" onClick={() => test.mutate()} loading={test.isPending}>
            Send test
          </Button>
        )}
      </Group>
      <Modal opened={asks} onClose={close} title="Allow write access?">
        <Text mb="md">Your assistant can then send messages as you, in every chat that it sees and that the Write-allow and Write-deny lists allow.</Text>
        <Button onClick={() => access.mutate(true)} loading={access.isPending}>
          Allow
        </Button>
      </Modal>
      <Text>
        Control what your assistant sees and where it writes with these lists. To add a chat, hold it in WhatsApp, then click <Kbd>More options</Kbd> &gt; <Kbd>Add to list</Kbd>.
      </Text>
      {Object.entries(LISTS).map(([name, description]) => {
        // The write lists change nothing with the write access off
        if (name.startsWith("Write-") && !device.write_allowed) {
          return null;
        }

        const missing = device.missing_lists.includes(name);
        return (
          <Group key={name} wrap="nowrap">
            <Text c={missing ? "red" : "green"}>
              {missing ? <CloseIcon size="16" role="img" aria-label="Not set up" /> : <CheckIcon size={16} role="img" aria-label="Set up" />}
            </Text>
            <Text flex={1}>
              <Kbd>{name}</Kbd>: {description}
            </Text>
            {missing && (
              <Button variant="default" onClick={() => create.mutate(name)} loading={create.isPending && create.variables === name}>
                Setup
              </Button>
            )}
          </Group>
        );
      })}
    </Stack>
  );
}
