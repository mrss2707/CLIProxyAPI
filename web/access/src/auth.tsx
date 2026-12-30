import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { api } from './api';
import type { PublicInfo, User } from './types';

interface AuthContextValue {
  user: User | null;
  publicInfo: PublicInfo | null;
  loading: boolean;
  oneTimeToken: string | null;
  setOneTimeToken: (tok: string | null) => void;
  refreshMe: () => Promise<void>;
  refreshPublicInfo: () => Promise<void>;
  setUser: (u: User | null) => void;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [publicInfo, setPublicInfo] = useState<PublicInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [oneTimeToken, setOneTimeToken] = useState<string | null>(null);

  const refreshPublicInfo = useCallback(async () => {
    try {
      const info = await api.getPublicInfo();
      setPublicInfo(info);
    } catch {
      // Public info may fail if server is unreachable during dev
    }
  }, []);

  const refreshMe = useCallback(async () => {
    try {
      const res = await api.getMe();
      setUser(res.user);
    } catch {
      setUser(null);
    }
  }, []);

  useEffect(() => {
    let active = true;
    (async () => {
      await Promise.all([refreshPublicInfo(), refreshMe()]);
      if (active) setLoading(false);
    })();
    return () => {
      active = false;
    };
  }, [refreshPublicInfo, refreshMe]);

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } finally {
      setUser(null);
      setOneTimeToken(null);
    }
  }, []);

  return (
    <AuthContext.Provider
      value={{
        user,
        publicInfo,
        loading,
        oneTimeToken,
        setOneTimeToken,
        refreshMe,
        refreshPublicInfo,
        setUser,
        logout,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider');
  return ctx;
}
