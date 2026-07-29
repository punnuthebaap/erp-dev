import { useRouter } from 'expo-router';
import { useEffect, useState } from 'react';
import {
  ActivityIndicator,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { useSession } from '@/lib/session';

export default function LoginScreen() {
  const router = useRouter();
  const { login, status } = useSession();

  const [identifier, setIdentifier] = useState('');
  const [pass, setPass] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (status === 'authenticated') router.replace('/(tabs)');
  }, [status, router]);

  async function onSubmit() {
    setError(null);
    setBusy(true);
    try {
      await login(identifier.trim(), pass);
      router.replace('/(tabs)');
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Sign in failed');
    } finally {
      setBusy(false);
    }
  }

  return (
    <KeyboardAvoidingView style={s.root} behavior={Platform.OS === 'ios' ? 'padding' : undefined}>
      <View style={s.card}>
        <Text style={s.title}>Sign in</Text>
        <Text style={s.sub}>Use your registered mobile number or email.</Text>

        <TextInput
          style={s.input}
          placeholder="Mobile or email"
          autoCapitalize="none"
          autoComplete="username"
          keyboardType="email-address"
          value={identifier}
          onChangeText={setIdentifier}
        />
        <TextInput
          style={s.input}
          placeholder="Password"
          secureTextEntry
          autoComplete="current-password"
          value={pass}
          onChangeText={setPass}
        />

        {error && <Text style={s.error}>{error}</Text>}

        <Pressable style={s.button} onPress={onSubmit} disabled={busy}>
          {busy ? <ActivityIndicator color="#fff" /> : <Text style={s.buttonText}>Sign in</Text>}
        </Pressable>
      </View>
    </KeyboardAvoidingView>
  );
}

const s = StyleSheet.create({
  root: { flex: 1, justifyContent: 'center', padding: 24 },
  card: { gap: 12 },
  title: { fontSize: 22, fontWeight: '600' },
  sub: { fontSize: 13, opacity: 0.6, marginBottom: 8 },
  input: {
    borderWidth: 1,
    borderColor: '#d4d4d8',
    borderRadius: 10,
    padding: 12,
    fontSize: 15,
  },
  button: {
    backgroundColor: '#1d4ed8',
    borderRadius: 10,
    padding: 14,
    alignItems: 'center',
    marginTop: 4,
  },
  buttonText: { color: '#fff', fontWeight: '600' },
  error: { color: '#dc2626', fontSize: 13 },
});
