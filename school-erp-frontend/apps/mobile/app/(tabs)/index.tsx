import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSession } from '@/lib/session';

export default function HomeScreen() {
  const { user, tenant, permissions, logout } = useSession();

  return (
    <ScrollView contentContainerStyle={s.root}>
      <Text style={s.greeting}>Hi {user?.full_name.split(' ')[0]}</Text>
      <Text style={s.sub}>{tenant?.name}</Text>

      <View style={s.card}>
        <Text style={s.label}>Role</Text>
        <Text style={s.value}>{user?.role_key.replace('_', ' ')}</Text>
      </View>
      <View style={s.card}>
        <Text style={s.label}>Permissions</Text>
        <Text style={s.value}>{Object.keys(permissions).length}</Text>
      </View>

      <Pressable style={s.signOut} onPress={() => void logout()}>
        <Text style={s.signOutText}>Sign out</Text>
      </Pressable>
    </ScrollView>
  );
}

const s = StyleSheet.create({
  root: { padding: 20, gap: 12 },
  greeting: { fontSize: 22, fontWeight: '600' },
  sub: { fontSize: 13, opacity: 0.6, marginBottom: 8 },
  card: {
    borderWidth: 1,
    borderColor: '#e4e4e7',
    borderRadius: 12,
    padding: 16,
    gap: 4,
  },
  label: { fontSize: 12, opacity: 0.6 },
  value: { fontSize: 16, fontWeight: '500', textTransform: 'capitalize' },
  signOut: { marginTop: 16, padding: 14, alignItems: 'center' },
  signOutText: { color: '#dc2626', fontWeight: '600' },
});
