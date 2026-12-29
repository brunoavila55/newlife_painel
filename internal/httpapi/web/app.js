"use strict";

const busca = document.getElementById("busca");
const botao = document.getElementById("consultar");
const situacao = document.getElementById("situacao");
const resultado = document.getElementById("resultado");

// Tudo que vem do MK entra como texto, nunca como HTML.
function criar(tag, classe, texto) {
  const el = document.createElement(tag);
  if (classe) el.className = classe;
  if (texto !== undefined) el.textContent = texto;
  return el;
}

function avisar(texto, erro) {
  situacao.textContent = texto;
  situacao.className = erro ? "erro" : "";
}

async function consultar(tipo, valor) {
  botao.disabled = true;
  resultado.replaceChildren();
  avisar("Consultando o MK…");
  try {
    const resposta = await fetch("/teste/consultar", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ tipo, valor }),
    });
    if (resposta.status === 401) {
      location.href = "/entrar";
      return;
    }
    const corpo = await resposta.json();
    if (corpo.status !== "ok") {
      avisar(corpo.erro.mensagem, true);
      return;
    }
    mostrar(corpo.dados, corpo.painel);
  } catch {
    avisar("Não foi possível falar com o servidor. Tente de novo.", true);
  } finally {
    botao.disabled = false;
  }
}

function mostrar(dados, painel) {
  const falhas = dados.consultas.filter((c) => c.erro).length;
  const cliente = dados.cd_cliente ? `Cliente ${dados.cd_cliente}: ` : "";
  avisar(`${cliente}${dados.consultas.length} consulta(s), ${falhas} com erro.`, false);

  if (dados.cadastros.length > 1) {
    const linha = criar("div", "cadastros");
    linha.append(criar("span", "", "Este documento tem mais de um cadastro:"));
    for (const c of dados.cadastros) {
      const b = criar("button", "discreto", `${c.codigo} · ${c.nome}${c.situacao ? ` (${c.situacao})` : ""}`);
      b.disabled = c.codigo === dados.cd_cliente;
      b.addEventListener("click", () => consultar("codigo", c.codigo));
      linha.append(b);
    }
    resultado.append(linha);
  }
  if (painel) {
    const s = criar("section");
    s.append(criar("h2", "", "O que o Upchat recebe"), criar("p", "rota", "GET /v1/painel"), criar("pre", "", JSON.stringify(painel, null, 2)));
    resultado.append(s);
  }
  for (const c of dados.consultas) resultado.append(cartao(c));
}

function cartao(c) {
  const s = criar("section");
  const topo = criar("div", "topo");
  const estado = `${c.erro ? "Erro" : "OK"}${c.http ? ` · HTTP ${c.http}` : ""} · ${c.duracao_ms} ms`;
  topo.append(criar("h2", "", c.titulo), criar("span", c.erro ? "erro" : "ok", estado));
  const params = Object.entries(c.parametros).map(([k, v]) => `${k}=${v}`).join("  ");
  s.append(topo, criar("p", "rota", `${c.rota}  ${params}`));
  if (c.erro) s.append(criar("p", "erro", c.erro));
  if (c.nota) s.append(criar("p", "nota", c.nota));

  const equipamentos = c.rota.endsWith("/pessoas/inventory") ? acharEquipamentos(c.resposta) : [];
  if (equipamentos.length) s.append(tabela(equipamentos));

  if (c.resposta !== null) {
    const d = criar("details");
    d.open = !equipamentos.length;
    const texto = typeof c.resposta === "string" ? c.resposta : JSON.stringify(c.resposta, null, 2);
    d.append(criar("summary", "", "Resposta original do MK"), criar("pre", "", texto));
    s.append(d);
  }
  return s;
}

// A documentação não mostra o começo da resposta, então procura em qualquer nível.
function acharEquipamentos(valor) {
  if (Array.isArray(valor)) return valor.flatMap(acharEquipamentos);
  if (!valor || typeof valor !== "object") return [];
  if ("idSerial" in valor || "descricaoProduto" in valor) return [valor];
  return Object.values(valor).flatMap(acharEquipamentos);
}

const COLUNAS = ["descricaoProduto", "idSerial", "serialFabricante", "macSerial", "status", "tipo", "cdContrato", "cidade"];

function tabela(itens) {
  const caixa = criar("div", "tabela");
  const t = criar("table");
  const cabeca = t.createTHead().insertRow();
  for (const nome of COLUNAS) cabeca.append(criar("th", "", nome));
  const corpo = t.createTBody();
  for (const item of itens) {
    const linha = corpo.insertRow();
    for (const nome of COLUNAS) linha.append(criar("td", "", item[nome] ?? "—"));
  }
  caixa.append(t);
  return caixa;
}

busca.addEventListener("submit", (e) => {
  e.preventDefault();
  consultar(document.getElementById("tipo").value, document.getElementById("valor").value);
});
