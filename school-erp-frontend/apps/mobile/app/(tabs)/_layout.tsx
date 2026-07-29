import { Redirect, Tabs } from 'expo-router';
import { ActivityIndicator, View } from 'react-native';
import { useSession } from '@/lib/session';

/**
 * The single role-aware app from the Phase 2 decision: one binary, one store
 * listing, and the tab set assembled from the signed-in user's role. A parent and
 * a teacher install the same APK and never see each other's navigation.
 *
 * R2 fills in Attendance and Notices. Every tab is declared once here with the
 * roles it serves, so adding Fees in R3 is one line rather than a fourth app.
 */
const TABS_BY_ROLE: Record<string, string[]> = {
  parent: ['index', 'attendance', 'notices'],
  student: ['index', 'attendance', 'notices'],
  teacher: ['index', 'attendance', 'notices'],
  admin: ['index', 'notices'],
  super_admin: ['index', 'notices'],
  accountant: ['index', 'notices'],
  receptionist: ['index', 'notices'],
  librarian: ['index', 'notices'],
};

export default function TabsLayout() {
  const { status, user } = useSession();

  if (status === 'loading') {
    return (
      <View style={{ flex: 1, justifyContent: 'center' }}>
        <ActivityIndicator />
      </View>
    );
  }
  if (status === 'anonymous' || !user) return <Redirect href="/login" />;

  const allowed = TABS_BY_ROLE[user.role_key] ?? ['index'];
  // href: null removes a tab rather than hiding it. This is navigation, not
  // authorisation — the server refuses the request either way — but a tab a role
  // can never use is noise, and noise is what makes people stop reading the app.
  const tab = (name: string) => (allowed.includes(name) ? undefined : null);

  return (
    <Tabs screenOptions={{ tabBarActiveTintColor: '#1d4ed8' }}>
      <Tabs.Screen name="index" options={{ title: 'Home', href: tab('index') }} />
      <Tabs.Screen name="attendance" options={{ title: 'Attendance', href: tab('attendance') }} />
      <Tabs.Screen name="notices" options={{ title: 'Notices', href: tab('notices') }} />
    </Tabs>
  );
}
