import { useEffect, useState, useSyncExternalStore } from 'react';
import { RemoteDeskClient } from './client';
import { Tile } from './components/Tile';
import type { Machine } from './types';

export default function App() {
  const [client] = useState(() => new RemoteDeskClient());
  const state = useSyncExternalStore(client.subscribe, client.getSnapshot);

  useEffect(() => {
    client.connect();
    return () => client.disconnect();
  }, [client]);

  const onlineCount = state.machines.filter((m) => m.online).length;

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <div className="brand-logo" aria-hidden="true">
            ◈
          </div>
          <div>
            <h1>RemoteDesk</h1>
            <p>Visión y control remoto · Fase 2 · LAN</p>
          </div>
        </div>
        <div className="topbar-actions">
          <span className={`conn ${state.connected ? 'conn-on' : 'conn-off'}`}>
            <span className="dot" />
            {state.connected ? 'Señalización conectada' : 'Sin conexión al servidor'}
          </span>
          <button className="btn btn-primary" onClick={() => client.addTile()}>
            + Agregar pantalla
          </button>
        </div>
      </header>

      <div className="layout">
        <section className="content">
          <div className="content-head">
            <h2>Pantallas</h2>
            <span className="muted">
              {state.tiles.length} {state.tiles.length === 1 ? 'tile' : 'tiles'} en grilla
            </span>
          </div>
          <div className="grid">
            {state.tiles.map((tile) => (
              <Tile
                key={tile.slot}
                tile={tile}
                stream={state.streams[tile.slot]}
                machines={state.machines}
                canRemove={state.tiles.length > 1}
                onWatch={(machineId) => client.watch(tile.slot, machineId)}
                onClear={() => client.clear(tile.slot)}
                onRetry={() => client.retry(tile.slot)}
                onRemove={() => client.removeTile(tile.slot)}
                onSetControlling={(on) => client.setControlling(tile.slot, on)}
                onControl={(msg) => client.sendControl(tile.slot, msg)}
                onSubmitPin={(pin) => client.submitPin(tile.slot, pin)}
              />
            ))}
          </div>
        </section>

        <aside className="sidebar">
          <MachinesPanel
            machines={state.machines}
            onlineCount={onlineCount}
            onWatch={(machineId) => client.watchInNextTile(machineId)}
          />
        </aside>
      </div>
    </div>
  );
}

function MachinesPanel({
  machines,
  onlineCount,
  onWatch,
}: {
  machines: Machine[];
  onlineCount: number;
  onWatch: (machineId: string) => void;
}) {
  return (
    <div className="panel">
      <div className="panel-head">
        <h2>Máquinas</h2>
        <span className="badge">{onlineCount} en línea</span>
      </div>

      {machines.length === 0 ? (
        <p className="hint">
          Todavía no hay máquinas registradas. Iniciá el agente en la PC que querés ver y
          aparecerá acá.
        </p>
      ) : (
        <ul className="machine-list">
          {machines.map((m) => (
            <li key={m.id} className="machine">
              <div className="machine-info">
                <div className="machine-alias" title={m.alias}>
                  {m.alias}
                </div>
                <div className="machine-meta">
                  <span className="mono">{m.id}</span> · {m.os}
                </div>
              </div>
              <div className="machine-side">
                <span
                  className={`status-dot ${m.online ? 'online' : 'offline'}`}
                  title={m.online ? 'En línea' : 'Desconectada'}
                />
                <button
                  className="btn btn-small"
                  disabled={!m.online}
                  onClick={() => onWatch(m.id)}
                >
                  Ver
                </button>
              </div>
            </li>
          ))}
        </ul>
      )}

      <p className="hint">
        Cada tile es una conexión WebRTC independiente. Podés mirar varias máquinas a la vez
        en la grilla; con <strong>Controlar</strong> el mouse y el teclado se envían a esa
        máquina (Esc suelta el control).
      </p>
    </div>
  );
}
