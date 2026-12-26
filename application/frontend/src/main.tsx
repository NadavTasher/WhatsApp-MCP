import "@mantine/core/styles.css";
import "@mantine/notifications/styles.css";

import { MantineProvider } from "@mantine/core";
import { Notifications, notifications } from "@mantine/notifications";
import { MutationCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { Authorize } from "./pages/authorize";
import { Home } from "./pages/home";

// The cache of the server data. Each action that worked reads the data again, and each one that failed shows a red notification.
const queryClient: QueryClient = new QueryClient({
  mutationCache: new MutationCache({
    onSuccess: () => queryClient.invalidateQueries(),
    onError: (error) => notifications.show({ color: "red", message: error.message }),
  }),
});

// The sign-in of the connector of an assistant comes with the signed request in the address, every other visit is the home page
const authorization = new URLSearchParams(window.location.search).get("authorization");

// The app in the root element of index.html, with the default Mantine theme in the color scheme of the browser
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <MantineProvider defaultColorScheme="auto">
        <Notifications />
        {authorization ? <Authorize authorization={authorization} /> : <Home />}
      </MantineProvider>
    </QueryClientProvider>
  </StrictMode>,
);
