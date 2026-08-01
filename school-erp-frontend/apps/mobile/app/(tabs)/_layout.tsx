import { Redirect, Tabs } from 'expo-router';
import { ActivityIndicator, View } from 'react-native';
import { canAtScope, type PermissionCode, type PermissionSet } from '@erp/types';
import { useSession } from '@/lib/session';

/**
 * The single role-aware app from the Phase 2 decision: one binary, one store
 * listing, and the tab set assembled from the signed-in user. A parent and a
 * teacher install the same APK and never see each other's navigation.
 *
 * Tabs are chosen by **permission**, not by role key.
 *
 * They were keyed on `role_key` until R3 stage 6, which was a latent bug of the
 * kind `lib/nav.ts` warns about on the web: roles are editable per school, so a
 * school cloning "Accountant" into "Fee Clerk" would have produced a login with
 * no tabs but Home. The session already carries the permission set — the same
 * thing the web sidebar is built from — so there is no reason to ask the role.
 */
interface TabDef {
  name: string;
  title: string;
  /** Undefined = everyone signed in. */
  permission?: PermissionCode;
  /**
   * Scope matters as much as possession. `fee.read` at `own` is a parent looking
   * at their child's bill; at `branch` it is the office running a register, which
   * is a desktop job. Same permission, different people, different screens.
   */
  ownOnly?: boolean;
}

const TABS: TabDef[] = [
  { name: 'index', title: 'Home' },
  { name: 'attendance', title: 'Attendance', permission: 'attendance.read' },
  { name: 'fees', title: 'Fees', permission: 'fee.read', ownOnly: true },
  { name: 'notices', title: 'Notices', permission: 'notice.read' },
];

function visible(tab: TabDef, perms: PermissionSet): boolean {
  if (!tab.permission) return true;
  const held = perms[tab.permission];
  if (held === undefined) return false;
  if (tab.ownOnly) return held === 'own';
  return canAtScope(perms, tab.permission, 'own');
}

export default function TabsLayout() {
  const { status, user, permissions } = useSession();

  if (status === 'loading') {
    return (
      <View style={{ flex: 1, justifyContent: 'center' }}>
        <ActivityIndicator />
      </View>
    );
  }
  if (status === 'anonymous' || !user) return <Redirect href="/login" />;

  return (
    <Tabs screenOptions={{ tabBarActiveTintColor: '#1d4ed8' }}>
      {TABS.map((t) => (
        <Tabs.Screen
          key={t.name}
          name={t.name}
          options={{
            title: t.title,
            // href: null removes a tab rather than hiding it. This is navigation,
            // not authorisation — the server refuses either way — but a tab a
            // person can never use is noise, and noise is what makes people stop
            // reading the app.
            href: visible(t, permissions) ? undefined : null,
          }}
        />
      ))}
    </Tabs>
  );
}
