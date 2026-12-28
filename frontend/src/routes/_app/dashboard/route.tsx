import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";
import { AppHeader } from "@/components/app-header";

export const Route = createFileRoute("/_app/dashboard")({
  beforeLoad: ({ context, location }) => {
    if (context.auth && !context.auth.isSignedIn) {
      throw redirect({ to: "/sign-in", search: { redirect: location.href } });
    }
  },
  component: DashboardLayout,
});

function DashboardLayout() {
  return (
    <>
      <AppHeader />
      <Outlet />
    </>
  );
}
