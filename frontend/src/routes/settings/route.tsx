import { createFileRoute, redirect } from "@tanstack/react-router";
import { UserProfile } from "@clerk/clerk-react";
import { Github } from "lucide-react";
import { AppSidebar } from "@/components/app-sidebar";
import { GithubSettings } from "@/components/github-settings";
import { PageHeader } from "@/components/page-header";

export const Route = createFileRoute("/settings")({
  beforeLoad: ({ context, location }) => {
    if (context.auth && !context.auth.isSignedIn) {
      throw redirect({ to: "/sign-in", search: { redirect: location.href } });
    }
  },
  component: SettingsLayout,
});

function SettingsLayout() {
  return (
    <div className="flex min-h-screen">
      <AppSidebar settingsActive />
      <main className="mx-auto min-w-0 max-w-6xl flex-1 px-4 py-10 sm:px-6 lg:px-8">
        <PageHeader title="Settings" description="Your account, security and integrations" />
        <UserProfile
          routing="path"
          path="/settings"
          appearance={{
            elements: {
              rootBox: { width: "100%" },
              cardBox: { width: "100%", maxWidth: "none", boxShadow: "none" },
            },
          }}
        >
          <UserProfile.Page
            label="GitHub"
            url="github"
            labelIcon={<Github className="h-4 w-4" />}
          >
            <GithubSettings />
          </UserProfile.Page>
        </UserProfile>
      </main>
    </div>
  );
}
