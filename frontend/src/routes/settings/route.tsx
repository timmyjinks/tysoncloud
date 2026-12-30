import { createFileRoute, redirect } from "@tanstack/react-router";
import { UserProfile } from "@clerk/clerk-react";
import { Blocks } from "lucide-react";
import { AppSidebar } from "@/components/app-sidebar";
import { IntegrationsSettings } from "@/components/integrations-settings";
import { PageHeader } from "@/components/page-header";

export const Route = createFileRoute("/settings")({
  beforeLoad: ({ context, location }) => {
    if (context.auth && !context.auth.isSignedIn) {
      throw redirect({ to: "/sign-in", search: { redirect: location.href } });
    }
  },
  component: SettingsLayout,
});

const flatProfile = {
  layout: { unsafe_disableDevelopmentModeWarnings: true },
  variables: { colorNeutral: "#f4ede1" },
  elements: {
    rootBox: { width: "100%" },
    cardBox: {
      width: "100%",
      maxWidth: "none",
      height: "auto",
      border: "none",
      borderRadius: 0,
      boxShadow: "none",
      overflow: "visible",
    },
    navbar: {
      "@media (min-width: 48.01em)": {
        background: "transparent",
        padding: 0,
        marginRight: "3rem",
        gap: "2rem",
        "& div:has(> h1)": { display: "none" },
      },
    },
    navbarMobileMenuRow: { background: "transparent", padding: "0 0 1rem" },
    scrollBox: {
      background: "transparent",
      border: "none",
      borderRadius: 0,
      boxShadow: "none",
      overflow: "visible",
    },
    pageScrollBox: { padding: 0, overflow: "visible" },
    footer: { background: "transparent" },
  },
};

function SettingsLayout() {
  return (
    <div className="flex min-h-screen">
      <AppSidebar settingsActive />
      <main className="mx-auto min-w-0 max-w-6xl flex-1 px-4 py-10 sm:px-6 lg:px-8">
        <PageHeader title="Settings" description="Your account, security and integrations" />
        <UserProfile
          routing="path"
          path="/settings"
          appearance={flatProfile}
        >
          <UserProfile.Page
            label="Integrations"
            url="integrations"
            labelIcon={<Blocks className="h-4 w-4" />}
          >
            <IntegrationsSettings />
          </UserProfile.Page>
        </UserProfile>
      </main>
    </div>
  );
}
