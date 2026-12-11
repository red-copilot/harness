# arXiv 摘要语料

按关键词分组抓取，时间不限，每组按提交日期倒序，单组上限 200 篇。
来源是 arXiv Atom API（`export.arxiv.org`），摘要为原文。

去重后 931 篇。一篇命中多组时，组名都记在索引里。

| 关键词组 | 命中（去重后计入） | 文件 |
|---|---|---|
| penetration-testing | 129 | [penetration-testing.md](penetration-testing.md) |
| agent-harness | 200 | [agent-harness.md](agent-harness.md) |
| exploit-generation | 179 | [exploit-generation.md](exploit-generation.md) |
| red-team-agent | 177 | [red-team-agent.md](red-team-agent.md) |
| vuln-discovery-agent | 164 | [vuln-discovery-agent.md](vuln-discovery-agent.md) |
| offensive-security | 35 | [offensive-security.md](offensive-security.md) |
| attack-graph | 89 | [attack-graph.md](attack-graph.md) |
| ctf-agent | 66 | [ctf-agent.md](ctf-agent.md) |
| cited-by-reference-architecture | 20 | [index.json](index.json)（只有摘要，无分组正文） |

## 全部论文（新到旧）

| 日期 | arXiv | 标题 | 命中组 |
|---|---|---|---|
| 2026-12-08 | [2612.13578](https://arxiv.org/abs/2612.13578) | Rethinking LLM-based Web Vulnerability Scanning with Bounded Agency | penetration-testing, agent-harness |
| 2026-12-08 | [2612.12500](https://arxiv.org/abs/2612.12500) | Rosetta: Reinforcement Learning for Binary Decompilation via Differential Execution | exploit-generation |
| 2026-12-08 | [2612.13035](https://arxiv.org/abs/2612.13035) | Agentic AI Red Teaming Framework in the Military Domain | red-team-agent |
| 2026-12-08 | [2612.13651](https://arxiv.org/abs/2612.13651) | ARGOT: Detecting Zero-Day Vulnerabilities via Natural-Language Intermediate Representation | vuln-discovery-agent |
| 2026-12-08 | [2612.13621](https://arxiv.org/abs/2612.13621) | SimNet++: From Real Captures to Physically Interactive Worlds | agent-harness |
| 2026-12-08 | [2612.13458](https://arxiv.org/abs/2612.13458) | Shadows Bypassing the Perimeter: An Empirical Study of an Unauthorized LLM Agent Deployment and Privilege Abuse in AI4Science HPC | agent-harness |
| 2026-12-07 | [2612.12039](https://arxiv.org/abs/2612.12039) | Selection Biases in LLM Attack Agents: Vulnerabilities as Deception Surfaces | offensive-security |
| 2026-12-07 | [2612.11046](https://arxiv.org/abs/2612.11046) | Scaling Long-Horizon Cyber Red-Teaming Capabilities for Frontier LLMs | exploit-generation, red-team-agent |
| 2026-12-06 | [2612.09322](https://arxiv.org/abs/2612.09322) | Hardening Single Sign-On for a Multi-Tenant, Multi-Product Financial Platform: Proof-Bound Grants, Tenant-Scoped Handoff, and Step-Up Access for AI Agents | penetration-testing |
| 2026-12-06 | [2612.09971](https://arxiv.org/abs/2612.09971) | RELAY: A Benchmark for Evaluating the Remediation Value of AI-Generated Security Reports | exploit-generation, agent-harness |
| 2026-12-06 | [2612.10049](https://arxiv.org/abs/2612.10049) | Self-Activating LLM Backdoors | agent-harness |
| 2026-12-06 | [2612.09713](https://arxiv.org/abs/2612.09713) | Eggshell: Benchmarking Automated Attacks on AI Agents with Threat Snapshots | agent-harness |
| 2026-12-05 | [2612.08464](https://arxiv.org/abs/2612.08464) | AI Versus Hackers in Sustained Offensive Cyber Engagements | attack-graph |
| 2026-12-05 | [2612.08678](https://arxiv.org/abs/2612.08678) | Harness4D: Closed-Loop 4D Perception, Physical Verification, and Interaction-Specific Refinement for Agentic Monocular Real2Sim | agent-harness |
| 2026-12-04 | [2612.06948](https://arxiv.org/abs/2612.06948) | SoK: Security Benchmarking for Autonomous AI Agents | offensive-security, exploit-generation, red-team-agent |
| 2026-12-04 | [2612.07666](https://arxiv.org/abs/2612.07666) | DriftKaller: Drift-Aware PoC Migration to Downstream Linux Kernels | exploit-generation |
| 2026-12-03 | [2612.06134](https://arxiv.org/abs/2612.06134) | StageGate-RSI: Stage-Decoupled Attribution and Statistically Gated Recursive Self-Improvement for Agentic Vulnerability Discovery | vuln-discovery-agent |
| 2026-12-03 | [2612.05131](https://arxiv.org/abs/2612.05131) | PathConFuzz: Constraint-Guided Fuzzing via Path Analysis for Web Applications | vuln-discovery-agent |
| 2026-12-03 | [2612.05877](https://arxiv.org/abs/2612.05877) | Big Data Architecture for Large Organizations:Incorporating Generative AI and Agentic AI | agent-harness |
| 2026-12-03 | [2612.05409](https://arxiv.org/abs/2612.05409) | Homogeneous control of security functions via cross-domain delegation | agent-harness |
| 2026-12-03 | [2612.05127](https://arxiv.org/abs/2612.05127) | How to Create a Benchmark: Best Practices in the Agentic Era | agent-harness |
| 2026-11-30 | [2612.00384](https://arxiv.org/abs/2612.00384) | Physical Coding for Brownfield Laboratory Automation with Multi-Modal Agentic Mobile AI Robot | exploit-generation |
| 2026-11-27 | [2611.37105](https://arxiv.org/abs/2611.37105) | LineageForge: Large Language Model for Constructing Verifiable Smart Contract Vulnerability Datasets at Scale | exploit-generation |
| 2026-11-27 | [2611.37917](https://arxiv.org/abs/2611.37917) | Training with Honeypots: Reshaping How LLMs Fail Under Adversarial Attacks | red-team-agent |
| 2026-11-27 | [2611.37857](https://arxiv.org/abs/2611.37857) | Monitoring Activations for Real-Time Detection of Cyber Misuse | red-team-agent |
| 2026-11-26 | [2611.35470](https://arxiv.org/abs/2611.35470) | Beyond Automation: How LLMs Change Human Penetration Testing | penetration-testing |
| 2026-11-26 | [2611.36552](https://arxiv.org/abs/2611.36552) | Agent Smith in Action: Internet-scale, Automated Security Analysis of MCP Tools | exploit-generation |
| 2026-11-26 | [2611.38067](https://arxiv.org/abs/2611.38067) | GATE-DT: Trust-Gated Operational Digital Twins for Secure Distributed Retail and E-Commerce | agent-harness |
| 2026-11-25 | [2611.35039](https://arxiv.org/abs/2611.35039) | From Assistant to Agent: Understanding Failures in LLM-Based Systems for Penetration Testing | penetration-testing |
| 2026-11-25 | [2611.34380](https://arxiv.org/abs/2611.34380) | AgentLens: Graph-guided Security Auditing for LLM-based Agents | attack-graph |
| 2026-11-25 | [2611.34669](https://arxiv.org/abs/2611.34669) | An Embedded Ergonomic Posture Monitoring and AI-Assisted Home Learning System on a Raspberry Pi 3B Edge Platform | agent-harness |
| 2026-11-24 | [2611.33486](https://arxiv.org/abs/2611.33486) | Benchmarking Open-Ended Vulnerability Discovery in Windows Kernel Binaries | exploit-generation |
| 2026-11-24 | [2611.32958](https://arxiv.org/abs/2611.32958) | Attestation is All You Need: Toward a Zero-Trust Architecture for HPC AI Agents | agent-harness |
| 2026-11-23 | [2611.31606](https://arxiv.org/abs/2611.31606) | Evaluating LLM Security Review Agents with Operationally Sourced Ground Truth | penetration-testing |
| 2026-11-23 | [2611.30590](https://arxiv.org/abs/2611.30590) | POMA: Beyond Final Flags -- Process-Level Evaluation of Base LLMs in Vulnerability Exploitation | ctf-agent, agent-harness |
| 2026-11-23 | [2611.31010](https://arxiv.org/abs/2611.31010) | Airlock: Robust Sandboxing and Governance of Rogue Agents | agent-harness |
| 2026-11-23 | [2611.30383](https://arxiv.org/abs/2611.30383) | Bounded Autonomy: A Trust-Anchored Defense Against Resource-Exhaustion Attacks on Tool-Augmented LLM Agents | agent-harness |
| 2026-11-23 | [2611.29977](https://arxiv.org/abs/2611.29977) | Conartist: Adaptive Agentic Red-Teaming of Computer-Using Agents against Multi-Step Prompt Injection | agent-harness |
| 2026-11-22 | [2611.29756](https://arxiv.org/abs/2611.29756) | Mitigating Nested GTP Attacks: A Closed-Loop eBPF Defense for 5G and Beyond Networks | agent-harness |
| 2026-11-21 | [2611.28584](https://arxiv.org/abs/2611.28584) | Right Verdict, Right Reason? An Execution-Grounded Study of Whether LLM Vulnerability Detectors Understand Vulnerabilities | exploit-generation |
| 2026-11-21 | [2611.28704](https://arxiv.org/abs/2611.28704) | Zero-Trust Formal Methods: AI Agents Build Verified Checkers for Untrusted Solvers | attack-graph |
| 2026-11-20 | [2611.27567](https://arxiv.org/abs/2611.27567) | Mjolnir: Finding and Reproducing Vulnerabilities in Root-of-Trust Firmware and RTL with Project-Grounded Agents | exploit-generation |
| 2026-11-20 | [2611.27426](https://arxiv.org/abs/2611.27426) | Cleave: Severing Guardrails and Auditing Spectral Coupling in Open-Weight LLMs | exploit-generation |
| 2026-11-20 | [2611.27180](https://arxiv.org/abs/2611.27180) | Learning Adaptive Defense Strategies: Fine-Tuned LLMs for Network Security Games under Network Mobility | attack-graph |
| 2026-11-20 | [2611.27729](https://arxiv.org/abs/2611.27729) | Do Alice and Bob Dream of the Oracle? Wishful Cryptanalysis | agent-harness |
| 2026-11-19 | [2611.25809](https://arxiv.org/abs/2611.25809) | ALIoTh: Orchestrating Multi-Agent LLMs for Autonomous IoT Penetration Testing | penetration-testing, agent-harness |
| 2026-11-19 | [2611.25790](https://arxiv.org/abs/2611.25790) | On the Reliability of CyberGym Evaluation: Task Material Consistency and Reference-Target Identity | exploit-generation |
| 2026-11-19 | [2611.25412](https://arxiv.org/abs/2611.25412) | ChainAgent: Automated Chainable Vulnerability Discovery in PHP Web Applications | attack-graph |
| 2026-11-18 | [2611.23947](https://arxiv.org/abs/2611.23947) | When Do Decision Models Help LLM-Driven Network Discovery? | penetration-testing, agent-harness |
| 2026-11-18 | [2611.24765](https://arxiv.org/abs/2611.24765) | LLM-Guided Cyber-Physical Attack Path Identification in Smart Grids | attack-graph |
| 2026-11-18 | [2611.24221](https://arxiv.org/abs/2611.24221) | Learning to Coordinate: LLM-Guided Workflow Evolution for Token-Efficient Red Teaming | red-team-agent |
| 2026-11-18 | [2611.24839](https://arxiv.org/abs/2611.24839) | Kaer: Security-Aware Replanning for Multi-Agent Systems | agent-harness |
| 2026-11-17 | [2611.23507](https://arxiv.org/abs/2611.23507) | ACaM: Automated Capability Modeling for Agentic AI Security | exploit-generation |
| 2026-11-17 | [2611.22761](https://arxiv.org/abs/2611.22761) | Network-Exposed Configuration Attacks on LLM-Controlled Social Robots | exploit-generation, attack-graph |
| 2026-11-17 | [2611.22583](https://arxiv.org/abs/2611.22583) | Evolution Under Fire: Evolving Agent Safety Harnesses with Adaptive Injection Stressors | agent-harness |
| 2026-11-17 | [2611.23346](https://arxiv.org/abs/2611.23346) | Securing and Auditing Long-Horizon LLM Agents: State-Transfer Auditing and Controls in the Agent Harness | agent-harness |
| 2026-11-16 | [2611.21579](https://arxiv.org/abs/2611.21579) | ScenarioForge: Resource-Grounded Generation and Execution Validation of Cyber Exercises | ctf-agent, attack-graph, agent-harness |
| 2026-11-16 | [2611.20514](https://arxiv.org/abs/2611.20514) | Beyond the Patch: Reconstructing an Incomplete-Fix Patch Bypass in LLM Agent Frameworks with Control-Gated, Benign Probes | exploit-generation, agent-harness |
| 2026-11-16 | [2611.21480](https://arxiv.org/abs/2611.21480) | RESILAGENT: A Three-Pillar Architecture for Cyber-Physical Resilience in Electrical Power and Energy Systems | agent-harness |
| 2026-11-16 | [2611.21259](https://arxiv.org/abs/2611.21259) | Evaluating Authorization and Trust Boundaries in Agentic Orchestration Frameworks | agent-harness |
| 2026-11-14 | [2611.19295](https://arxiv.org/abs/2611.19295) | Optional Traps: An Empirical Study of LLM Agents Against Credential Deception and Alert-Driven Revocation | attack-graph |
| 2026-11-14 | [2611.19267](https://arxiv.org/abs/2611.19267) | Small Harnesses, Default Checks, Limited Coverage: Bounded Model Checking in Practice | agent-harness |
| 2026-11-13 | [2611.18887](https://arxiv.org/abs/2611.18887) | We Have All the Cards: Securing Agent Cards at the Operational Trust Boundary of the Agent2Agent Protocol | agent-harness |
| 2026-11-13 | [2611.23314](https://arxiv.org/abs/2611.23314) | YUL: Bringing Software Supply Chain Security to Coding Agents | agent-harness |
| 2026-11-13 | [2611.17610](https://arxiv.org/abs/2611.17610) | PACE: More Agents, More Samples, or More Thinking? Untangling Coordination, Ensembling, and Test-Time Compute in Multi-Agent LLMs | cited-by-reference-architecture |
| 2026-11-12 | [2611.16588](https://arxiv.org/abs/2611.16588) | CrossPloit: A Benchmark for Cross-Version PoC Migration in Python Web Applications | exploit-generation |
| 2026-11-12 | [2611.16693](https://arxiv.org/abs/2611.16693) | MobileProbe: Adaptive Security Evaluation of Mobile Agents via Trajectory-Aware Injection | red-team-agent |
| 2026-11-12 | [2611.17304](https://arxiv.org/abs/2611.17304) | Where LLM Agents Get Stuck Debugging Databases: Access More Than Reasoning | agent-harness |
| 2026-11-12 | [2611.17115](https://arxiv.org/abs/2611.17115) | CapLite: Prompt-Injection Defense for Small Language Model Agents without Model-Written Security Artifacts | cited-by-reference-architecture |
| 2026-11-11 | [2611.14946](https://arxiv.org/abs/2611.14946) | LOHRE: Execution-Grounded Type Recovery via LLM-Orchestrated Hybrid Analysis | agent-harness |
| 2026-11-10 | [2611.13684](https://arxiv.org/abs/2611.13684) | BypassGym: A Benchmark for Evaluating AI Agents' Endpoint Defense Evasion Capabilities | penetration-testing, vuln-discovery-agent |
| 2026-11-10 | [2611.14493](https://arxiv.org/abs/2611.14493) | Comparative Analysis of Agent Evaluation Frameworks: Stability, Detection, and Discovery in Enterprise Analytics Agents | red-team-agent, agent-harness |
| 2026-11-10 | [2611.14227](https://arxiv.org/abs/2611.14227) | Model-Based Authoring of SOC Simulation Exercises for Cybersecurity Education | agent-harness |
| 2026-11-10 | [2611.14068](https://arxiv.org/abs/2611.14068) | What a CAGE 4 Score Measures: An Audit of a Learned Cyber-Defense Benchmark, Its Reference Defenders, and the Tables Built on Them | agent-harness |
| 2026-11-10 | [2611.13960](https://arxiv.org/abs/2611.13960) | From Attack Surface to Defense Architecture: Compositional Security for Agentic Coding Harnesses | agent-harness |
| 2026-11-09 | [2611.11861](https://arxiv.org/abs/2611.11861) | Scaling Adaptive Prompt Injection Attacks with Agent Swarms | red-team-agent |
| 2026-11-09 | [2611.11971](https://arxiv.org/abs/2611.11971) | Harness Matters: Measuring and Dissecting Security Resilience in Web Agents | agent-harness |
| 2026-11-07 | [2611.10843](https://arxiv.org/abs/2611.10843) | Agents of Chaos: A Systematization of Knowledge (SoK) on Malicious Attacks on Agentic AI Systems | attack-graph |
| 2026-11-06 | [2611.09161](https://arxiv.org/abs/2611.09161) | GreyZone: Production-quality Agentic Application Threats | red-team-agent |
| 2026-11-06 | [2611.09372](https://arxiv.org/abs/2611.09372) | Enabling Privacy-Preserving Natural Language Access to Industrial Smart Meter Data | agent-harness |
| 2026-11-06 | [2611.09364](https://arxiv.org/abs/2611.09364) | SafeOrchestrate: Runtime Checked Intent-Driven Orchestration for Cyber-Physical Systems | agent-harness |
| 2026-11-06 | [2611.09113](https://arxiv.org/abs/2611.09113) | Authorization Drift in LLM Agents: Evaluating Boundary Compliance in Multi-Step Tool Use | agent-harness |
| 2026-11-05 | [2611.08281](https://arxiv.org/abs/2611.08281) | Multimodal-SEA: Benchmarking AI Agent Security under Multimodal Social Engineering Attacks | red-team-agent, agent-harness |
| 2026-11-04 | [2611.06294](https://arxiv.org/abs/2611.06294) | A.S.E 2.0: Understanding How Repository Context Impacts the Security of LLM-Generated Code | exploit-generation |
| 2026-11-04 | [2611.06583](https://arxiv.org/abs/2611.06583) | PatchCon: Patch-aware Weighted Supervised Contrastive Learning for Vulnerability Detection | vuln-discovery-agent |
| 2026-11-03 | [2611.04196](https://arxiv.org/abs/2611.04196) | DoGNAVY-Exploit: Harnessing Parallel Open-Weight Agents for Stage-Aware Vulnerability Exploitation | agent-harness |
| 2026-11-02 | [2611.03854](https://arxiv.org/abs/2611.03854) | Towards Effective Fuzzing of EDK2 Components | agent-harness |
| 2026-11-02 | [2611.03434](https://arxiv.org/abs/2611.03434) | Optimize the Harness, Not the Model: Fitting a Minimal Agent to a Self-Hostable LLM for Investigative Analysis | agent-harness |
| 2026-11-01 | [2611.01585](https://arxiv.org/abs/2611.01585) | StateGate: A Behavioral-Fidelity Prompt Optimization Method for Long-Chain LLM Agents | agent-harness |
| 2026-10-31 | [2611.01001](https://arxiv.org/abs/2611.01001) | GURU: A Hierarchical Neuro-Symbolic Multi-Agent System for Verification-Aware Automation of Mission-Critical Digital Engineering and Operations | agent-harness |
| 2026-10-31 | [2611.00729](https://arxiv.org/abs/2611.00729) | AGENTCAP: Capability-Based Runtime Authorization for Secure LLM Agent Execution | cited-by-reference-architecture |
| 2026-10-30 | [2610.41272](https://arxiv.org/abs/2610.41272) | ANGLER: Verifier-Grounded Benchmarking with an Adaptive Attacker for Web Agents | red-team-agent |
| 2026-10-29 | [2610.40721](https://arxiv.org/abs/2610.40721) | MetaVul: Agentic Harness Discovery for Vulnerability Detection | vuln-discovery-agent, agent-harness |
| 2026-10-29 | [2611.00138](https://arxiv.org/abs/2611.00138) | Kerkoporta: Injecting Structured-Output Backdoors in Reasoning Coding Agents | agent-harness |
| 2026-10-29 | [2610.40042](https://arxiv.org/abs/2610.40042) | UPPAAi: Towards LLM-Assisted Modeling, Verification, Analysis and Synthesis | agent-harness |
| 2026-10-29 | [2610.39433](https://arxiv.org/abs/2610.39433) | ARBITRA: Robust Document-Level ATT&CK Extraction via Multi-Expert Argumentation | agent-harness |
| 2026-10-28 | [2610.38799](https://arxiv.org/abs/2610.38799) | CARI: Cross-Boundary Adversarial Runtime Injection in Coding-Agent Workflows | agent-harness |
| 2026-10-28 | [2610.38617](https://arxiv.org/abs/2610.38617) | How Deterministic SAST and AI Security Agents Divide the Work: Coverage, Harness Policy and Cost in Snyk VulnBench 2.0 | agent-harness |
| 2026-10-27 | [2610.37901](https://arxiv.org/abs/2610.37901) | Scan Before You Install: Detecting and Mitigating Local and Composite Vulnerabilities in Skills | exploit-generation |
| 2026-10-27 | [2610.36626](https://arxiv.org/abs/2610.36626) | Measuring Users' Security and Privacy Concerns About Third-Party Community Bots on Discord | exploit-generation |
| 2026-10-27 | [2610.36422](https://arxiv.org/abs/2610.36422) | What Victims Take Away: Attack Reuse and Defense Revision after Prompt-Injection Attacks | red-team-agent |
| 2026-10-27 | [2610.37415](https://arxiv.org/abs/2610.37415) | The Envelope Layer: An Underestimated Surface of LLM Agent Defense | agent-harness |
| 2026-10-25 | [2610.34290](https://arxiv.org/abs/2610.34290) | Repairing Broken Access Control in Web Applications with LLMs: An Empirical Benchmark Study | exploit-generation |
| 2026-10-24 | [2610.33756](https://arxiv.org/abs/2610.33756) | Enhancing LLM-Based Vulnerability Detection via Representation-Aware Logical Ensemble | vuln-discovery-agent |
| 2026-10-24 | [2610.33716](https://arxiv.org/abs/2610.33716) | VulDec: Vulnerability Detection in Binaries via Neural Decompilation | vuln-discovery-agent |
| 2026-10-24 | [2610.33509](https://arxiv.org/abs/2610.33509) | Can Agentic Code Review Catch Vulnerabilities Before They Are Merged? | agent-harness |
| 2026-10-23 | [2610.32155](https://arxiv.org/abs/2610.32155) | Detecting Insecure Compositions of Clean Agent Skills via Capability-Flow Graph Analysis | agent-harness |
| 2026-10-22 | [2610.31844](https://arxiv.org/abs/2610.31844) | SEMPRE: Semantic-Aware Protocol Reverse Engineering via Consistency-Driven Joint Optimization | vuln-discovery-agent |
| 2026-10-22 | [2610.31831](https://arxiv.org/abs/2610.31831) | Ulysses: A Security Harness For Synthesizing Verifiable Web Exploits | agent-harness |
| 2026-10-22 | [2610.31000](https://arxiv.org/abs/2610.31000) | SecLog-Bench: A Scalable Benchmark for Cybersecurity Log Reasoning with Scaffolded Evidence | agent-harness |
| 2026-10-22 | [2610.31778](https://arxiv.org/abs/2610.31778) | Benchmarks Are Surprisingly Compaction-Friendly | cited-by-reference-architecture |
| 2026-10-21 | [2610.29155](https://arxiv.org/abs/2610.29155) | 5uGUE: Agentic Hardware-in-the-Loop Fuzzing for 5G Devices and beyond | vuln-discovery-agent |
| 2026-10-21 | [2610.30436](https://arxiv.org/abs/2610.30436) | Secure Agentic AI and Multimodal Intelligence in 6G Communication Systems | agent-harness |
| 2026-10-21 | [2610.29379](https://arxiv.org/abs/2610.29379) | Where AI Vulnerability Discovery Harnesses Go Quiet: Structural False Negatives and Hidden Vulnerabilities | agent-harness |
| 2026-10-20 | [2610.28802](https://arxiv.org/abs/2610.28802) | How Much Does the Harness Matter, and for Whom? A Multi-Model Study of Context in LLM-Driven Vulnerability Discovery | exploit-generation, agent-harness |
| 2026-10-19 | [2610.27244](https://arxiv.org/abs/2610.27244) | AutoRedClaw: Automated Red-Teaming for Claw-Style Agents | red-team-agent, agent-harness |
| 2026-10-19 | [2610.25916](https://arxiv.org/abs/2610.25916) | Secure Agentic Coding through Counterexample-Grounded Feedback | agent-harness |
| 2026-10-18 | [2610.24999](https://arxiv.org/abs/2610.24999) | SoK: PIAtlas: Decomposing the Unbounded Prompt Injection Attack Space | red-team-agent |
| 2026-10-17 | [2610.24896](https://arxiv.org/abs/2610.24896) | Peer Pressure: Execution-Verified Co-Evolution of Attacker and Defender Populations for Code Security | agent-harness |
| 2026-10-17 | [2610.24741](https://arxiv.org/abs/2610.24741) | SecODD: Adapting the Operational Design Domain from Driving Autonomy to Autonomous Cyber Defense | agent-harness |
| 2026-10-16 | [2610.23035](https://arxiv.org/abs/2610.23035) | VulnSAGE: Adjudicating SAST Reports by Connecting LLM Reasoning to Program Structure | exploit-generation |
| 2026-10-16 | [2610.22943](https://arxiv.org/abs/2610.22943) | When Core-Network Elements Become Reachable: Field-Level Exploitability Analysis in Diameter | exploit-generation |
| 2026-10-16 | [2610.23109](https://arxiv.org/abs/2610.23109) | Trojan Horse: Automated Repository Poisoning against Coding Agents | red-team-agent, agent-harness |
| 2026-10-16 | [2610.23449](https://arxiv.org/abs/2610.23449) | GatewayBench: Unified Capability and Security Evaluation Platform for MCP Gateways | agent-harness |
| 2026-10-16 | [2610.24035](https://arxiv.org/abs/2610.24035) | TRACE: Governing AI-Assisted Research with Principles from Computer Science | agent-harness |
| 2026-10-15 | [2610.22702](https://arxiv.org/abs/2610.22702) | ACE: An AI-Orchestrated Intrusion Detection and Compliance Mapping Engine | agent-harness |
| 2026-10-14 | [2610.20902](https://arxiv.org/abs/2610.20902) | Thinking in Graphs: Neo4j-Backed Exploit-Chain Reasoning for LLM Penetration-Testing Agents | penetration-testing, agent-harness |
| 2026-10-14 | [2610.20962](https://arxiv.org/abs/2610.20962) | PAGE404: Breaking GPU Isolation Through Hardware-assisted Page Migration | exploit-generation |
| 2026-10-14 | [2610.20245](https://arxiv.org/abs/2610.20245) | P2Patch: Exploit-Guided Vulnerability Repair | attack-graph |
| 2026-10-14 | [2610.19498](https://arxiv.org/abs/2610.19498) | What You Sign Is Not What You Run: The Verifiability Gap in Quantized LLM Supply Chains | agent-harness |
| 2026-10-14 | [2610.19342](https://arxiv.org/abs/2610.19342) | Why Do Agent Teams Fail Across Boundaries? A Failure Taxonomy for Agent-to-Agent Systems with Private States | agent-harness |
| 2026-10-13 | [2610.17542](https://arxiv.org/abs/2610.17542) | Discovery or Memorization? A Faithful Benchmark for Real-World Business-Logic Vulnerability Discovery | exploit-generation, vuln-discovery-agent |
| 2026-10-13 | [2610.17907](https://arxiv.org/abs/2610.17907) | SpecCloak: Probing Harmful Code Generation through Engineering Specifications | red-team-agent |
| 2026-10-13 | [2610.18230](https://arxiv.org/abs/2610.18230) | Holding Agents Accountable with Verifiable Agent Insurance | agent-harness |
| 2026-10-13 | [2610.17651](https://arxiv.org/abs/2610.17651) | Code2Worlds-2: Physically Plausible Agent Harness for Embodied World Simulation | agent-harness |
| 2026-10-12 | [2610.16550](https://arxiv.org/abs/2610.16550) | CT0: Cybersecurity Transformer | offensive-security |
| 2026-10-12 | [2610.16015](https://arxiv.org/abs/2610.16015) | Computational Reflective Equilibrium for Agentic AI: A Rawlsian Alignment Scaffold for Governance | agent-harness |
| 2026-10-10 | [2610.14729](https://arxiv.org/abs/2610.14729) | No, Your Tools Are Not Enough: It's Time to Bring Agents to the Hunt | vuln-discovery-agent |
| 2026-10-10 | [2610.14818](https://arxiv.org/abs/2610.14818) | A Reference Architecture for Integrating Agentic AI into Enterprise Software: Responsibilities, Interactions, and Variability | agent-harness |
| 2026-10-09 | [2610.14350](https://arxiv.org/abs/2610.14350) | Natural Code Transformation Confuses Agents in Vulnerability Analysis | vuln-discovery-agent |
| 2026-10-09 | [2610.14180](https://arxiv.org/abs/2610.14180) | Unconstrained CTI-REALM with Open-Weights | agent-harness |
| 2026-10-09 | [2610.13651](https://arxiv.org/abs/2610.13651) | ToFu: Exploiting and Fuzzing the LLM-Orchestrator-Tool Trust Boundary | agent-harness |
| 2026-10-08 | [2610.11602](https://arxiv.org/abs/2610.11602) | Where Do the Tokens Go? Understanding and Reducing Costs in LLM Agents for Vulnerability Discovery | exploit-generation |
| 2026-10-08 | [2610.12436](https://arxiv.org/abs/2610.12436) | Ecology of AI Agents: Collaboration Creates a Population Threshold for Takeoff | red-team-agent |
| 2026-10-08 | [2610.11959](https://arxiv.org/abs/2610.11959) | MiMo-V2.6: Scaling Reinforcement Learning Towards Self-Improvement | agent-harness |
| 2026-10-07 | [2610.10150](https://arxiv.org/abs/2610.10150) | On the Reliability of LLM-Based Vulnerability Patching Benchmarks | exploit-generation |
| 2026-10-07 | [2610.09906](https://arxiv.org/abs/2610.09906) | Constrained-Action AI Remediation for SIEM/XDR via a NeMo-Guardrails Proxy | red-team-agent |
| 2026-10-06 | [2610.08951](https://arxiv.org/abs/2610.08951) | ASPIRE: Agentic Safety & Prompt Injection Red-teaming Engine | red-team-agent, vuln-discovery-agent |
| 2026-10-06 | [2610.07639](https://arxiv.org/abs/2610.07639) | HarnessSecurity-Bench: Do Security Mechanisms Really Protect Coding Agent Harnesses? | agent-harness |
| 2026-10-05 | [2610.06584](https://arxiv.org/abs/2610.06584) | Does AI Help Cyber Attackers or Defenders? Evidence from Nonpublic Vulnerabilities and Subsequent Attacks | exploit-generation |
| 2026-10-05 | [2610.07386](https://arxiv.org/abs/2610.07386) | NetAgent: Multi-Task Agentic Network Traffic Analysis Made Practical | agent-harness |
| 2026-10-05 | [2610.06001](https://arxiv.org/abs/2610.06001) | AgentSpy: Making AI Agent Behavior Observable | agent-harness |
| 2026-10-05 | [2610.07274](https://arxiv.org/abs/2610.07274) | A Trust Layer for Agent Evaluation | cited-by-reference-architecture |
| 2026-10-04 | [2610.04878](https://arxiv.org/abs/2610.04878) | Bounded Reasoning: Cognitive Hierarchy in Human-versus-AI Cyber Defense | attack-graph |
| 2026-10-03 | [2610.04243](https://arxiv.org/abs/2610.04243) | Autonomous Active Directory Exploitation via Multi-Model Harness Orchestration: A Benchmark Study with NeuroSploit on GOAD | penetration-testing, agent-harness |
| 2026-10-03 | [2610.04589](https://arxiv.org/abs/2610.04589) | StegoMemory: Agentic Memory Acts as Covert Steganographic Channel | red-team-agent |
| 2026-10-03 | [2610.04639](https://arxiv.org/abs/2610.04639) | When Talk Isn't Code: Comparing LLM Agents That Simulate and Develop Software | agent-harness |
| 2026-10-03 | [2610.04504](https://arxiv.org/abs/2610.04504) | The Same Zero: Why Identical ASR Can Imply Different Guarantees in LLM-Agent Security | agent-harness |
| 2026-10-02 | [2610.02869](https://arxiv.org/abs/2610.02869) | AgentTrap: Stateful Feedback Deception against Autonomous Penetration Testing Agents | penetration-testing |
| 2026-10-02 | [2610.03930](https://arxiv.org/abs/2610.03930) | Resilient Multi-Agent Target Localization and Tracking via BAG-Aware Mutual Information Maximization under False Data Injection Attacks | attack-graph |
| 2026-10-02 | [2610.03383](https://arxiv.org/abs/2610.03383) | CVE2AP: Automated Generation of PDDL-Encoded Attack Paths via Large Language Models | attack-graph |
| 2026-10-02 | [2610.03820](https://arxiv.org/abs/2610.03820) | From Requirements to Attack Trees: Grounded LLM Agents for Design-Time Security Review | attack-graph |
| 2026-10-02 | [2610.03153](https://arxiv.org/abs/2610.03153) | EvoRiskBench: An Evolving Benchmark for Runtime Security Risks in Workspace Agents | agent-harness |
| 2026-10-01 | [2610.00977](https://arxiv.org/abs/2610.00977) | ABSENTIA: Detecting Broken Access Control Vulnerabilities in Web Applications | agent-harness |
| 2026-09-30 | [2610.00590](https://arxiv.org/abs/2610.00590) | Towards Hierarchical Cyber Defense with Large Language Models: From Planning to Execution | red-team-agent |
| 2026-09-30 | [2610.00557](https://arxiv.org/abs/2610.00557) | No One Architecture Fits All: A Cross-Environment Evaluation of Hierarchical Red Team Agents | red-team-agent |
| 2026-09-30 | [2610.00392](https://arxiv.org/abs/2610.00392) | Measuring LLM Agent Defenses by Layer: GDA Measurement and an Envelope-Layer Attack-Defense Model | red-team-agent |
| 2026-09-30 | [2609.38983](https://arxiv.org/abs/2609.38983) | Approval Laundering: Systematizing Approval--Execution Binding Failures in AI Coding-Agent Harnesses | agent-harness |
| 2026-09-29 | [2609.36675](https://arxiv.org/abs/2609.36675) | Gödel Forest: Balancing Search Depth and Breadth for Data-Centric Recursive Self-Improvement | agent-harness |
| 2026-09-28 | [2609.35909](https://arxiv.org/abs/2609.35909) | Cheap to Hypothesize, Costly to Verify: The Defense Surface of Agentic Vulnerability Discovery | exploit-generation, vuln-discovery-agent |
| 2026-09-28 | [2609.34359](https://arxiv.org/abs/2609.34359) | Improving Large Language Models for Code through Runtime Program-State Reasoning | exploit-generation |
| 2026-09-28 | [2609.35414](https://arxiv.org/abs/2609.35414) | AI-Based Vulnerability Assessment Capability and Cyber Attack Graph Analysis | attack-graph |
| 2026-09-28 | [2609.34132](https://arxiv.org/abs/2609.34132) | From Attack Success to Attack Severity: Counterfactual Memory Attacks on LLM Agents | attack-graph |
| 2026-09-28 | [2609.34790](https://arxiv.org/abs/2609.34790) | CoSec: Benchmarking Agent Security in Communities | agent-harness |
| 2026-09-28 | [2609.35912](https://arxiv.org/abs/2609.35912) | MMSkillRisk: Can Agents Stay Safe When Multimodal Skills Become Traps? | agent-harness |
| 2026-09-28 | [2609.34080](https://arxiv.org/abs/2609.34080) | LoRo-Mark:Provably Lossless and Robust Agent Watermarking | agent-harness |
| 2026-09-27 | [2609.33628](https://arxiv.org/abs/2609.33628) | Climbing the Hill: Prompt Injection Red-Teaming Against Frontier Models with Curriculum Reinforcement Learning | red-team-agent |
| 2026-09-27 | [2609.35886](https://arxiv.org/abs/2609.35886) | Agentic Commerce Bench: Measuring Fraud Detection for Agents That Spend Money | agent-harness |
| 2026-09-26 | [2609.32691](https://arxiv.org/abs/2609.32691) | Silent Failures in Agentic Security Evaluation: A Validated Harness for Tool-Call Mediation Under Indirect Prompt Injection | agent-harness |
| 2026-09-26 | [2609.32424](https://arxiv.org/abs/2609.32424) | CyberClear: A Benchmark for LLM Agent Systems on APT Attack Chain Provenance | agent-harness |
| 2026-09-25 | [2609.31318](https://arxiv.org/abs/2609.31318) | AgentXploit: Autonomous Repository-to-Runtime Red-Teaming for AI Agents | attack-graph |
| 2026-09-25 | [2609.31562](https://arxiv.org/abs/2609.31562) | Agentic Economies for Autonomous Scientific Discovery | agent-harness |
| 2026-09-25 | [2609.30824](https://arxiv.org/abs/2609.30824) | Crypto-bound identity-verified capability tokens for coordinating distributed AI agents: A proposal | agent-harness |
| 2026-09-24 | [2609.28940](https://arxiv.org/abs/2609.28940) | Calibrated Decision Models for Autonomous Penetration-Testing Harnesses: JEV and Laya as System One Decision Layers for LLM-Driven Pentest Agents | penetration-testing, agent-harness |
| 2026-09-24 | [2609.29126](https://arxiv.org/abs/2609.29126) | The Fly That Stopped: Mushroom-Body-Inspired Habituation as a Reward-Free Scheduling Prior for Autonomous Penetration Testing | vuln-discovery-agent |
| 2026-09-24 | [2609.29454](https://arxiv.org/abs/2609.29454) | Demystifying Agent Skills for Smart Contract Auditing: Design, Effectiveness, Behavioral Impact | agent-harness |
| 2026-09-23 | [2609.30325](https://arxiv.org/abs/2609.30325) | ScopeBench: Do Agents Preserve Engagement Boundaries Under Goal Pressure? | penetration-testing, offensive-security, agent-harness |
| 2026-09-23 | [2609.28585](https://arxiv.org/abs/2609.28585) | Persistent Billable State: Denial-of-Wallet Attacks and Defenses in Tool-Calling LLM Agents | agent-harness |
| 2026-09-23 | [2609.28572](https://arxiv.org/abs/2609.28572) | Where Cyber Agents Struggle: Bottleneck Analysis of Multi-Stage LLM Agents | agent-harness |
| 2026-09-23 | [2609.28559](https://arxiv.org/abs/2609.28559) | Who Is Behind the Harness? Verifying Model Identity in Coding Agents through Behavioral Fingerprinting | agent-harness |
| 2026-09-23 | [2609.27567](https://arxiv.org/abs/2609.27567) | CCR: Towards a Common, Quality-Gated CACAO Integrations Registry for European Cybersecurity Automation | agent-harness |
| 2026-09-22 | [2609.26555](https://arxiv.org/abs/2609.26555) | Rouxii: Exploiting Honeypots with Deception-Aware AI Pentesters | penetration-testing |
| 2026-09-22 | [2609.25591](https://arxiv.org/abs/2609.25591) | Evaluating Coding Agents on Kernel Exploit Generation | exploit-generation |
| 2026-09-22 | [2609.27030](https://arxiv.org/abs/2609.27030) | Kubernetes Misconfigurations in the Wild: Taxonomy, Evolution, and Automated Repair with Large Language Models | agent-harness |
| 2026-09-22 | [2609.26749](https://arxiv.org/abs/2609.26749) | Metrics Failure in LLM-Based Code Vulnerability Repair: An Empirical Study and a Change-Aware Screen | agent-harness |
| 2026-09-21 | [2609.25425](https://arxiv.org/abs/2609.25425) | From functioning to evolving: A complex systems perspective on future self-organised federated energy communities | agent-harness |
| 2026-09-20 | [2609.23894](https://arxiv.org/abs/2609.23894) | Connecting the Dots in Agentic AI Security: A Cross-Dimensional Threat Taxonomy, Evaluation Maturity, and Open Challenges | red-team-agent |
| 2026-09-19 | [2609.22664](https://arxiv.org/abs/2609.22664) | From Capability to Assurance in Autonomous Penetration-Testing Harnesses: A Framework and Reference Implementation | penetration-testing, ctf-agent, exploit-generation, agent-harness |
| 2026-09-19 | [2609.22792](https://arxiv.org/abs/2609.22792) | SelfOp: An Optimization Algorithm for Self-Improving Security Agents | vuln-discovery-agent, agent-harness |
| 2026-09-17 | [2609.20614](https://arxiv.org/abs/2609.20614) | Inference-Engine Fingerprinting Attacks are Practical: Exploring Model-Driven Environmental Discovery, Exploitation, and Escape | exploit-generation |
| 2026-09-17 | [2609.20063](https://arxiv.org/abs/2609.20063) | Robust Workflow Generation via Adversarial Learning for Audio Deepfake Detection | agent-harness |
| 2026-09-16 | [2609.19140](https://arxiv.org/abs/2609.19140) | AgentLSD: Evaluating AI Security Agents Under Adversarial Task Contamination | ctf-agent |
| 2026-09-16 | [2609.19201](https://arxiv.org/abs/2609.19201) | EvoSherlock: Towards Agentic Lifelong Evolution for Unseen Long-Tailed Security-Critical Events in Videos | agent-harness |
| 2026-09-15 | [2609.16694](https://arxiv.org/abs/2609.16694) | Toward Secure AI-Powered Penetration Testing Agents: Security Threats, Guardrails, and Architectural Perspectives | penetration-testing, offensive-security |
| 2026-09-15 | [2609.17817](https://arxiv.org/abs/2609.17817) | Reflections on Trusting Trust, Revisited: Contaminating Self-Modifying AI Coding Agents with Poisoned Benchmarks | exploit-generation |
| 2026-09-14 | [2609.15887](https://arxiv.org/abs/2609.15887) | The Model Proposes, the Code Disposes: A Pre-Registered Ablation of a Verifier-and-Acceptance Stage in an LLM-Orchestrated Offensive-Security Agent | offensive-security |
| 2026-09-14 | [2609.15523](https://arxiv.org/abs/2609.15523) | Automating Attack Graph Construction for Agentic Pentesting. Towards Neuro-Symbolic Vulnerability Hunting | ctf-agent, attack-graph |
| 2026-09-14 | [2609.16231](https://arxiv.org/abs/2609.16231) | RuleAutoPilot: Synthesizing Deployable Suricata Rules from Network Traffic | agent-harness |
| 2026-09-14 | [2609.15906](https://arxiv.org/abs/2609.15906) | Authorization Architectures for Tool-Using AI Agents | agent-harness |
| 2026-09-12 | [2609.13889](https://arxiv.org/abs/2609.13889) | When Malicious Instructions Persist: Persistent Memory Poisoning Attack on Harness-Based Agents | agent-harness |
| 2026-09-11 | [2609.12841](https://arxiv.org/abs/2609.12841) | A Graph-Based Approach for Mapping Kernel-Level Telemetry to MITRE ATT&CK | red-team-agent |
| 2026-09-10 | [2609.12001](https://arxiv.org/abs/2609.12001) | Scan the Skill, Govern the Action: Composing Registry Verdicts with Runtime Consequence Control | agent-harness |
| 2026-09-10 | [2609.11024](https://arxiv.org/abs/2609.11024) | The Missing Boundary: How Autonomous Agents Lose Control | cited-by-reference-architecture |
| 2026-09-09 | [2609.10780](https://arxiv.org/abs/2609.10780) | Big Enough to Break Out: Tracking the Rising Capability of LLM Penetration-Testing Agents | penetration-testing, agent-harness |
| 2026-09-09 | [2609.10036](https://arxiv.org/abs/2609.10036) | Belief-State Engine: Augmenting LLMs for Principled Planning Under Partial Observability | attack-graph |
| 2026-09-09 | [2609.09647](https://arxiv.org/abs/2609.09647) | Black-Box Red Teaming of Agentic AI: A Taxonomy-Driven Framework for Automated Risk Discovery | red-team-agent |
| 2026-09-09 | [2609.10412](https://arxiv.org/abs/2609.10412) | Towards Scalable and Cost-Efficient Vulnerability Detection: A Study on Automatic Query Generation | vuln-discovery-agent |
| 2026-09-08 | [2609.08093](https://arxiv.org/abs/2609.08093) | LLM-Based Penetration Testing in the Presence of Honeypots | penetration-testing, vuln-discovery-agent |
| 2026-09-08 | [2609.08418](https://arxiv.org/abs/2609.08418) | Feyospace-v1: How the Cyber Mercury Seven Trained Frontier Cyber Models | ctf-agent |
| 2026-09-08 | [2609.09087](https://arxiv.org/abs/2609.09087) | PrivEscalate: Measuring and Augmenting the Threat of LLM-Automated Linux Privilege Escalation | red-team-agent |
| 2026-09-08 | [2609.09386](https://arxiv.org/abs/2609.09386) | LLMSec-AV: A Vulnerability Taxonomy and LLM-Driven Software Weakness Discovery Framework for Autonomous Vehicles | agent-harness |
| 2026-09-07 | [2609.07344](https://arxiv.org/abs/2609.07344) | Staying on the Attack Path: Structured State for Long-Horizon Automated Penetration Testing | penetration-testing, ctf-agent, vuln-discovery-agent |
| 2026-09-07 | [2609.08040](https://arxiv.org/abs/2609.08040) | VEX-Bench: Benchmarking LLM Agents for Assessing Exploitability of Software Supply Chain Vulnerabilities | agent-harness |
| 2026-09-03 | [2609.04075](https://arxiv.org/abs/2609.04075) | PatchBench: Evaluating AI Agents for Vulnerability Patching | exploit-generation |
| 2026-09-03 | [2609.04159](https://arxiv.org/abs/2609.04159) | SENTINEL-RL: Offloading Topological Reasoning from LLM Agents in the Security Operations Center | red-team-agent |
| 2026-09-03 | [2609.04495](https://arxiv.org/abs/2609.04495) | Rethinking Indirect Prompt Injection as a Test-Time Search Problem | agent-harness |
| 2026-09-02 | [2609.02647](https://arxiv.org/abs/2609.02647) | PrimSynth: An Agentic Approach to Discover, Validate, and Synthesize Exploit Primitives for Linux Kernel Vulnerabilities | exploit-generation |
| 2026-09-01 | [2609.01185](https://arxiv.org/abs/2609.01185) | Reveree: Diagnosing LLM Reverse-Engineering Agents | ctf-agent, vuln-discovery-agent |
| 2026-09-01 | [2609.01503](https://arxiv.org/abs/2609.01503) | The Data Problem in Software Vulnerability Analysis: Artifacts, Quality, and Consumption | exploit-generation |
| 2026-09-01 | [2609.00595](https://arxiv.org/abs/2609.00595) | SoK: When Safe Agents Fail Together: The Security of Multi Agent LLM Systems | attack-graph |
| 2026-09-01 | [2609.01222](https://arxiv.org/abs/2609.01222) | What's in Your Agent's Context? Context Privilege Escalation Attacks against AI Agent Harness | agent-harness |
| 2026-08-30 | [2609.00060](https://arxiv.org/abs/2609.00060) | A Formal Analysis of Agent Payment Protocols | exploit-generation |
| 2026-08-30 | [2608.30041](https://arxiv.org/abs/2608.30041) | Reachability-Based Capability Confinement for LLM Agents under Indirect Prompt Injection | agent-harness |
| 2026-08-30 | [2608.29615](https://arxiv.org/abs/2608.29615) | Forward-Deployed Full-Stack Engineering for Autonomous Cloud MLOps | agent-harness |
| 2026-08-30 | [2608.29596](https://arxiv.org/abs/2608.29596) | A Systematic Survey of Agentic Skills: Architecture, Lifecycle, and Security | agent-harness |
| 2026-08-29 | [2609.29647](https://arxiv.org/abs/2609.29647) | AgentKernel: The Trust-Native Agentic Operating System | agent-harness |
| 2026-08-28 | [2609.29547](https://arxiv.org/abs/2609.29547) | When Agents Act Unwatched: The Reduced-Supervision Paradox in Agentic AI | agent-harness |
| 2026-08-28 | [2608.28490](https://arxiv.org/abs/2608.28490) | LLM-Based Agents for Software and Systems Security: Approaches, Applications, and Assessment | agent-harness |
| 2026-08-27 | [2608.27215](https://arxiv.org/abs/2608.27215) | From Security Events to Conflict States: A Three-layer Cyber Defense Scenario Model for Enhanced Cyber Situational Awareness | attack-graph |
| 2026-08-27 | [2608.26867](https://arxiv.org/abs/2608.26867) | BekchiAI: Measuring, Observing, and Controlling LLM Agents in One Click | agent-harness |
| 2026-08-27 | [2608.26699](https://arxiv.org/abs/2608.26699) | KubeCap: A Framework for Capability Minimization in Kubernetes via Static Analysis and LLM-Assisted Rule Inference | agent-harness |
| 2026-08-26 | [2608.26237](https://arxiv.org/abs/2608.26237) | How Do LLM Agents Actually Get the Flag? Trace-Level Provenance for Agentic Offensive Security Evaluation | penetration-testing, offensive-security, ctf-agent |
| 2026-08-25 | [2608.25158](https://arxiv.org/abs/2608.25158) | FuzzingBrain-Bench V1: Evaluating Open-Ended Bug Discovery by LLMs | exploit-generation |
| 2026-08-24 | [2608.23858](https://arxiv.org/abs/2608.23858) | Beyond the Mandate: A Systematic Security Analysis of the Agent Payments Protocol (AP2) | exploit-generation |
| 2026-08-24 | [2608.23181](https://arxiv.org/abs/2608.23181) | CyberFactory: Scaling Cyber Security Capabilities with Instances from the Wild | exploit-generation, agent-harness |
| 2026-08-23 | [2608.22275](https://arxiv.org/abs/2608.22275) | CodeMechanic: Bug-Property-Guided Program Mitigation | exploit-generation |
| 2026-08-23 | [2608.22512](https://arxiv.org/abs/2608.22512) | HANSARD: A Reference Architecture for Forensic Readiness, Runtime Witnessing, and Graded Attribution in Autonomous Multi-Agent AI Systems | agent-harness |
| 2026-08-23 | [2608.22152](https://arxiv.org/abs/2608.22152) | The Collaboration Tax: How Much LLM Multi-Agent Systems Pay to Coordinate | cited-by-reference-architecture |
| 2026-08-21 | [2608.20966](https://arxiv.org/abs/2608.20966) | Structured but Fragile: On the Limits of LLMs in Cybersecurity Decision-Making | attack-graph |
| 2026-08-21 | [2608.21107](https://arxiv.org/abs/2608.21107) | Large Language Models at the Intersection of Software Engineering and Software Security:An Evidence-Centered Structured Survey and Research Agenda | agent-harness |
| 2026-08-21 | [2608.21101](https://arxiv.org/abs/2608.21101) | ClawSentry: A Progressive Multi-Tier Security Monitor for Safeguarding Autonomous LLM Agents | agent-harness |
| 2026-08-20 | [2608.20554](https://arxiv.org/abs/2608.20554) | aiXamine: Unified Black-Box Evaluation of Cross-Dimensional Trade-offs in LLM Safety, Security, and Privacy | red-team-agent, agent-harness |
| 2026-08-20 | [2608.20614](https://arxiv.org/abs/2608.20614) | Evaluating Skills, Not Just Agents: Agentic Continuous Evaluation of Skills | agent-harness |
| 2026-08-20 | [2609.27856](https://arxiv.org/abs/2609.27856) | Agentic AI Cybersecurity Framework | agent-harness |
| 2026-08-19 | [2608.21444](https://arxiv.org/abs/2608.21444) | Agentic AI for Safety-critical Multi-drone Systems: Challenges and Opportunities | exploit-generation |
| 2026-08-18 | [2608.17671](https://arxiv.org/abs/2608.17671) | Benchmarking Automated Security Patch Backporting: How Far Are We? | exploit-generation |
| 2026-08-18 | [2608.17597](https://arxiv.org/abs/2608.17597) | HarnessRisk: A Lifecycle-Oriented Benchmark for Agent Harness Safety | agent-harness |
| 2026-08-18 | [2608.17220](https://arxiv.org/abs/2608.17220) | PACE: Policy-Attested Contract Execution for Safe AI Agents in Decentralized Finance | agent-harness |
| 2026-08-17 | [2608.16393](https://arxiv.org/abs/2608.16393) | Security Assessment of DeepSeek Harness with A.I.G: Evaluating Resistance to Indirect Prompt Injection | agent-harness |
| 2026-08-16 | [2608.21423](https://arxiv.org/abs/2608.21423) | Agentic Security: A Systematization of Tools, Failure Modes, and Design Laws for LLM-Driven Penetration Testing | red-team-agent, agent-harness |
| 2026-08-15 | [2608.15108](https://arxiv.org/abs/2608.15108) | Beyond Direct Access: Resource Hijacking in LLM Agents | agent-harness |
| 2026-08-14 | [2608.14352](https://arxiv.org/abs/2608.14352) | ATLAS: Discovering Agent Strategies through LLM-Guided Abstraction and Automata Learning | penetration-testing, exploit-generation |
| 2026-08-14 | [2608.14216](https://arxiv.org/abs/2608.14216) | MazeRunner: Nonlinear Task and Clue Orchestration for LLM-driven Black-Box Automated Penetration Testing | penetration-testing, attack-graph, agent-harness |
| 2026-08-14 | [2608.14876](https://arxiv.org/abs/2608.14876) | Workspace Topology as an Attack Vector in Agentic Coding Assistants | agent-harness |
| 2026-08-14 | [2608.14306](https://arxiv.org/abs/2608.14306) | Sensor-Driven Mission Synthesis for UAV/UGV Swarms: A TB-CSPN Coordination Architecture with Hardware-Enforced Safety | agent-harness |
| 2026-08-13 | [2608.12996](https://arxiv.org/abs/2608.12996) | ATOBench: Tracing How Autonomous Penetration-Testing Agents Verify Vulnerabilities When Target Evidence Lies | penetration-testing |
| 2026-08-13 | [2608.12977](https://arxiv.org/abs/2608.12977) | Beyond Handcrafted Security: Towards Self-Evolving Defense for LLM Agents | agent-harness |
| 2026-08-12 | [2608.12593](https://arxiv.org/abs/2608.12593) | DiG-bench: Discovery in Games | agent-harness |
| 2026-08-11 | [2608.13608](https://arxiv.org/abs/2608.13608) | Evaluating Agentic Learning Harness Capabilities Without Labels via the Scaling Hypothesis | agent-harness |
| 2026-08-11 | [2608.10714](https://arxiv.org/abs/2608.10714) | Conversational Orchestration for Organic 6G | agent-harness |
| 2026-08-11 | [2608.11274](https://arxiv.org/abs/2608.11274) | Agent Safety Should Be a Runtime Contract | agent-harness |
| 2026-08-10 | [2608.09567](https://arxiv.org/abs/2608.09567) | From Runnable to Verifiable: An Independent Reproducibility Study of LLM/Agent-Driven Vulnerability Validation Artifacts | exploit-generation |
| 2026-08-10 | [2608.09526](https://arxiv.org/abs/2608.09526) | RangeFactory: Scalable Construction of Multi-Hop Cyber Ranges | attack-graph, agent-harness |
| 2026-08-10 | [2608.10171](https://arxiv.org/abs/2608.10171) | Generating Attacks for LLMs with GFlowNets | red-team-agent |
| 2026-08-10 | [2608.09740](https://arxiv.org/abs/2608.09740) | Security Tests as Executable Specifications for LLM Code Generation: Benefits, Trade-offs, and Coverage Limits | agent-harness |
| 2026-08-10 | [2608.09524](https://arxiv.org/abs/2608.09524) | STAIR: Effective Incident Response Using an End-to-End Agentic Planning Framework | agent-harness |
| 2026-08-08 | [2608.08131](https://arxiv.org/abs/2608.08131) | Compositional Threat Analysis of Latent Compromise in LLM Agent Systems: The Order 66 Scenario | agent-harness |
| 2026-08-07 | [2608.07226](https://arxiv.org/abs/2608.07226) | Dual-Node NVIDIA DGX Spark over Tailscale: A Remote-Access Testbed for Distributed LLM Training and Cyber-Threat-Intelligence Fine-Tuning | exploit-generation |
| 2026-08-07 | [2608.07779](https://arxiv.org/abs/2608.07779) | The Capability Ladder: A Curriculum-Modernization Framework for Workforce Readiness in the AI Era | agent-harness |
| 2026-08-06 | [2608.06651](https://arxiv.org/abs/2608.06651) | CyberLLM: A Multi-Agent LLM Framework for Autonomous Detection and Guarded Response in Automotive Cybersecurity | agent-harness |
| 2026-08-06 | [2608.06112](https://arxiv.org/abs/2608.06112) | From Siloed Algorithms to Compliance-First Agentic Platforms: A Multi-Layered Architecture for Hospital AI Systems | agent-harness |
| 2026-08-06 | [2608.05792](https://arxiv.org/abs/2608.05792) | When Agentic AI Meets Integrated Sensing and Communication | agent-harness |
| 2026-08-05 | [2608.05108](https://arxiv.org/abs/2608.05108) | Agent Against Agent: An Agentic System for Automatic Prompt Injection Red Teaming | red-team-agent |
| 2026-08-05 | [2608.04317](https://arxiv.org/abs/2608.04317) | Trident : How to Break Deep Reinforcement Learning Cyber Defenses (Agentic) | red-team-agent |
| 2026-08-04 | [2608.03134](https://arxiv.org/abs/2608.03134) | CLEAR: Causal Context-Based Agentic Reasoning for Vulnerability Detection | vuln-discovery-agent |
| 2026-08-03 | [2608.01938](https://arxiv.org/abs/2608.01938) | D-MUTRA: DLT-based MUTual Remote Attestation for Multi-Agent Systems | exploit-generation |
| 2026-08-03 | [2608.01639](https://arxiv.org/abs/2608.01639) | Mutate to Bypass: Autonomous Endpoint Evasion via Knowledge-Driven Multi-Agent Orchestration | exploit-generation |
| 2026-08-03 | [2608.02001](https://arxiv.org/abs/2608.02001) | VulnGym: Benchmarking Coding Agents for Repository-Level Vulnerability Detection | vuln-discovery-agent |
| 2026-08-03 | [2608.16921](https://arxiv.org/abs/2608.16921) | MITRE-SAGE: A Multi-Agent Cybersecurity Question-Answering Model | agent-harness |
| 2026-08-02 | [2608.21393](https://arxiv.org/abs/2608.21393) | Spyre-Accelerated Retrieval-Augmented Generation on IBM LinuxONE: A Cloud-Native Architecture for Secure, High-Throughput Enterprise AI Inference | agent-harness |
| 2026-08-02 | [2611.00002](https://arxiv.org/abs/2611.00002) | An Agentic OS Kernel for Flexible and Enhanced Semantics | agent-harness |
| 2026-08-02 | [2608.01001](https://arxiv.org/abs/2608.01001) | From AI Technical Debt to Agentic Technical Debt: A Systematic Mapping of Root Causes and Manifestations in Agentic AI Systems | agent-harness |
| 2026-08-01 | [2608.00692](https://arxiv.org/abs/2608.00692) | Vul4Py: Benchmarking Automated Vulnerability Repair in Python with Paired Exploit and Functional Oracles | exploit-generation |
| 2026-08-01 | [2608.00718](https://arxiv.org/abs/2608.00718) | Adversarial Attacks in Multi-Agent LLM Pipelines: Unveiling Structural Vulnerabilities in Agentic AI Architectures | agent-harness |
| 2026-07-31 | [2607.29422](https://arxiv.org/abs/2607.29422) | AgenticRepair: Multi-Faceted Program Context Engineering for Agentic Vulnerability Repair | agent-harness |
| 2026-07-31 | [2608.11242](https://arxiv.org/abs/2608.11242) | Lost in Context Compaction: When LLM Systems Drop Side Constraints | cited-by-reference-architecture |
| 2026-07-30 | [2607.28147](https://arxiv.org/abs/2607.28147) | Agent Harness Distillation: Inference-Time Harness Extraction and Exploitation in Autonomous Multi-Agent Systems | agent-harness |
| 2026-07-29 | [2607.26998](https://arxiv.org/abs/2607.26998) | AgentSnare: Learning to Delay, Divert, and Defuse Autonomous Web Penetration Agents | penetration-testing |
| 2026-07-29 | [2607.27518](https://arxiv.org/abs/2607.27518) | Automated Transcript Analysis for Detecting Flaws in Agentic Benchmarks | exploit-generation |
| 2026-07-29 | [2607.27528](https://arxiv.org/abs/2607.27528) | ThreatForest: Multi-Agent Attack Tree Generation with Pluggable TTP Framework Mapping | agent-harness |
| 2026-07-29 | [2607.27080](https://arxiv.org/abs/2607.27080) | MemSecBench: Tracking Agent Memory Poisoning from Persistence to Consequence and Repair | agent-harness |
| 2026-07-29 | [2607.27288](https://arxiv.org/abs/2607.27288) | Open Security Benchmark: Towards Autonomous Enterprise Cyber Defense | agent-harness |
| 2026-07-29 | [2607.26791](https://arxiv.org/abs/2607.26791) | SecRespond: Benchmarking AI Agents for Real-World Post-Compromise Incident Response | agent-harness |
| 2026-07-28 | [2607.26314](https://arxiv.org/abs/2607.26314) | StealthBench: Measuring Operational Stealth in Autonomous Offensive-Security Agents | offensive-security, red-team-agent, agent-harness |
| 2026-07-28 | [2607.25379](https://arxiv.org/abs/2607.25379) | Cyber-Capable AI Agents: Vulnerabilities, Evaluation Containment, and Defensive Response | offensive-security |
| 2026-07-28 | [2607.25995](https://arxiv.org/abs/2607.25995) | Does Runtime Topology Context Improve LLM-Generated Kubernetes Security Patches? | agent-harness |
| 2026-07-28 | [2607.25890](https://arxiv.org/abs/2607.25890) | Distributing Security Controls Through Harness Engineering | agent-harness |
| 2026-07-27 | [2607.25131](https://arxiv.org/abs/2607.25131) | Beyond the Post Hoc User Study: Modeling Visual Decision-Making with Active Inference | exploit-generation |
| 2026-07-27 | [2607.24964](https://arxiv.org/abs/2607.24964) | ALIBI: Adaptive Agentic Attacks on LLM-Based Vulnerability Detectors via Adversarial Code Comments | vuln-discovery-agent |
| 2026-07-27 | [2610.00015](https://arxiv.org/abs/2610.00015) | From Proposal to Verified Effect: Praxa, an Evidence-Bound Harness for Governed AI Agent Execution | agent-harness |
| 2026-07-26 | [2607.23710](https://arxiv.org/abs/2607.23710) | The Illusion of Secure LLM Code: Closing the Security Gap via Iterative Reprompting | penetration-testing |
| 2026-07-25 | [2609.20834](https://arxiv.org/abs/2609.20834) | Towards Secure Cloud-Native Computing: Unveiling Kubernetes Misconfigurations with Large Language Models | agent-harness |
| 2026-07-24 | [2607.22076](https://arxiv.org/abs/2607.22076) | PoCEvolve: Generating Proof-of-Concept Exploits from Security Patches with Vulnerability-Aware Prompt Evolution | exploit-generation |
| 2026-07-23 | [2607.21325](https://arxiv.org/abs/2607.21325) | Cryptographically verifiable authorization for autonomous AI agents: a falsifiable hypothesis and proof of concept | exploit-generation |
| 2026-07-23 | [2607.20911](https://arxiv.org/abs/2607.20911) | Tencent WorkBuddy Bench: A Multi-Domain Coding-Agent Benchmark with Contamination-Resistant Task Construction | agent-harness |
| 2026-07-22 | [2607.20255](https://arxiv.org/abs/2607.20255) | The Ethics of Autonomous AI Agents for Offensive Security | penetration-testing, offensive-security |
| 2026-07-22 | [2607.19742](https://arxiv.org/abs/2607.19742) | An Automated Framework for Extracting Reachable Attack Chains from Cyber Threat Intelligence Reports | attack-graph |
| 2026-07-22 | [2607.20216](https://arxiv.org/abs/2607.20216) | Small, Free, and Effective: Orchestrating Open-Weight Small Language Models to Outperform Single LLM for Malware Analysis | agent-harness |
| 2026-07-21 | [2609.17558](https://arxiv.org/abs/2609.17558) | Developer Investment in Agentic Platforms: Capability Spillovers, Hold-Up, and Portability | agent-harness |
| 2026-07-20 | [2607.18575](https://arxiv.org/abs/2607.18575) | RECEIPT: Deterministic, Reward-Hacking-Resistant Verification for White-Box Agentic XSS Discovery | exploit-generation |
| 2026-07-20 | [2607.18108](https://arxiv.org/abs/2607.18108) | GARAGE: Characterizing the Automation Boundary in LLM-based Attack Graph Generation | attack-graph |
| 2026-07-20 | [2607.18538](https://arxiv.org/abs/2607.18538) | CryptanalysisBench: Can LLMs do Cryptanalysis? | agent-harness |
| 2026-07-20 | [2607.18063](https://arxiv.org/abs/2607.18063) | Adaptive Adversaries: A Multi-Turn, Multi-LLM Benchmark for LLM Agent Security | agent-harness |
| 2026-07-18 | [2607.16632](https://arxiv.org/abs/2607.16632) | CLOSER-Bench: Evaluating Budgeted Cross-Stage Design Closure for Hardware Agents | agent-harness |
| 2026-07-17 | [2607.15673](https://arxiv.org/abs/2607.15673) | Beyond Detection: Agentic Attack Synthesis and Simulation for Smart Contracts | exploit-generation, vuln-discovery-agent |
| 2026-07-16 | [2607.15263](https://arxiv.org/abs/2607.15263) | Beyond Success Rate: Cost-Aware Evaluation of Offensive and Defensive Security Agents | penetration-testing, ctf-agent |
| 2026-07-16 | [2607.15143](https://arxiv.org/abs/2607.15143) | Setup Complete, Now You Are Compromised: Weaponizing Setup Instructions Against AI Coding Agents | agent-harness |
| 2026-07-15 | [2607.14006](https://arxiv.org/abs/2607.14006) | Rethinking Penetration Testing for AI-Enabled Systems: From Resource Compromise to Behavioral Objective Violation | penetration-testing |
| 2026-07-15 | [2607.13411](https://arxiv.org/abs/2607.13411) | Evaluating Frontier AI Agents as Autonomous Clinical Security Auditors | agent-harness |
| 2026-07-14 | [2607.12723](https://arxiv.org/abs/2607.12723) | Bulkhead: Automated Semantic Detection and Remediation of Container Escape Vulnerabilities | exploit-generation |
| 2026-07-14 | [2607.12662](https://arxiv.org/abs/2607.12662) | Internet of Agentic Things: Networked AI Agents for Closed-Loop IoT Orchestration | agent-harness |
| 2026-07-14 | [2607.12619](https://arxiv.org/abs/2607.12619) | Agentic Service-Oriented Computing: A Manifesto for the Next Frontier of Service-Oriented Computing | agent-harness |
| 2026-07-13 | [2607.13085](https://arxiv.org/abs/2607.13085) | Baselines Before Architecture: Evaluating Coding Agents for Autonomous Penetration Testing | penetration-testing, agent-harness |
| 2026-07-13 | [2607.11288](https://arxiv.org/abs/2607.11288) | Mako: A Self-Evolving Agentic Operating System (SE-AOS) for Autonomous Web Exploitation | ctf-agent |
| 2026-07-13 | [2607.12177](https://arxiv.org/abs/2607.12177) | The Emerging Paradigm of Geospatial Foundation Models: From Pre-Training to Agentic Reasoning | agent-harness |
| 2026-07-13 | [2607.12113](https://arxiv.org/abs/2607.12113) | Toward Trustworthy Autonomous Science: A Two-Year Community Roadmap | agent-harness |
| 2026-07-11 | [2607.10315](https://arxiv.org/abs/2607.10315) | Understanding Implicit Trust Errors in Core Carrier Networks through Multi-Agent Flaw Discovery and Analysis | exploit-generation |
| 2026-07-10 | [2607.09653](https://arxiv.org/abs/2607.09653) | VEXAIoT: Autonomous IoT Vulnerability EXploitation using AI Agents | penetration-testing, offensive-security, ctf-agent, vuln-discovery-agent |
| 2026-07-09 | [2607.08231](https://arxiv.org/abs/2607.08231) | Simulating the Resident: Generating Executable Smart Home Schedules via LLM Personas | exploit-generation |
| 2026-07-09 | [2607.08288](https://arxiv.org/abs/2607.08288) | From Legacy Documentation to OSCAL: An MCP-Based Agent Pipeline for Threat-Informed Continuous Compliance in Critical Infrastructure | attack-graph |
| 2026-07-08 | [2607.07774](https://arxiv.org/abs/2607.07774) | ScopeJudge: Cost-Aware Pre-Execution Gating for Offensive Security Agents | offensive-security |
| 2026-07-07 | [2607.07738](https://arxiv.org/abs/2607.07738) | REFORGE: A Laboratory for Benchmarking LLM Reverse Engineering with Auditable Ground Truth | offensive-security, exploit-generation |
| 2026-07-07 | [2607.16269](https://arxiv.org/abs/2607.16269) | From Intent to Infrastructure: LLM-Driven Agent Compilers for ISAC Networks | exploit-generation |
| 2026-07-07 | [2607.05775](https://arxiv.org/abs/2607.05775) | Beyond the Leaderboard: A Synthesis of Tool-Use, Planning, and Reasoning Failures in Large Language Model Agents | agent-harness |
| 2026-07-07 | [2607.05743](https://arxiv.org/abs/2607.05743) | The Balkanization of Execution-Security Research for AI Coding Agents: Isolation, Access Control, and Time-of-Check-to-Time-of-Use Vulnerabilities | agent-harness |
| 2026-07-04 | [2607.03963](https://arxiv.org/abs/2607.03963) | Neuro-Symbolic Reasoning for Vulnerability Detection | vuln-discovery-agent |
| 2026-07-03 | [2607.03238](https://arxiv.org/abs/2607.03238) | An Empirical Study of Downstream Adaptation for Agent Skills | agent-harness |
| 2026-07-03 | [2607.02873](https://arxiv.org/abs/2607.02873) | Determinants and Limits of LLM Security-Tool Orchestration: A Study with HexStrike-AI | agent-harness |
| 2026-07-02 | [2607.01764](https://arxiv.org/abs/2607.01764) | Mastermind: Strategy-grounded Learning for Repository-Scale Vulnerability Reproduction | exploit-generation |
| 2026-07-02 | [2607.01760](https://arxiv.org/abs/2607.01760) | Refploit: Facilitating Exploit Construction via Code-Agent Trajectory Repair | exploit-generation |
| 2026-07-02 | [2607.01742](https://arxiv.org/abs/2607.01742) | Knowledge Over Parameters: Evolving Smart Contract Vulnerability Detection | vuln-discovery-agent |
| 2026-07-02 | [2607.02389](https://arxiv.org/abs/2607.02389) | Steerability via constraints: a substrate for scalable oversight of coding agents | agent-harness |
| 2026-07-02 | [2607.01919](https://arxiv.org/abs/2607.01919) | ElephantAgent: Contextual State Continuity in Agentic Systems | agent-harness |
| 2026-07-02 | [2607.01640](https://arxiv.org/abs/2607.01640) | AgentFlow: Building Agent Dependency Graphs for Static Analysis of Agent Programs | agent-harness |
| 2026-07-01 | [2607.02605](https://arxiv.org/abs/2607.02605) | A Survey of LLM-Driven Penetration Testing: Taxonomy, Co-Evolution, and Open Challenges | penetration-testing, ctf-agent |
| 2026-07-01 | [2607.00820](https://arxiv.org/abs/2607.00820) | Knowledge-Enhanced Agentic Vulnerability Repair | exploit-generation, vuln-discovery-agent |
| 2026-07-01 | [2607.01510](https://arxiv.org/abs/2607.01510) | Janus: a Playground for User-Involved Agentic Permission Management | agent-harness |
| 2026-07-01 | [2609.04218](https://arxiv.org/abs/2609.04218) | A Governance Methodology Layer for AI-Assisted Software Development: Defect Taxonomy, Controlled Ablation, and a Test of Process-Over-Capability | agent-harness |
| 2026-06-30 | [2606.31639](https://arxiv.org/abs/2606.31639) | A Lifecycle and Application-Stack Survey of Large Language Model Vulnerabilities: Attacks, Risks, Defenses, and Open Problems | red-team-agent |
| 2026-06-30 | [2606.31227](https://arxiv.org/abs/2606.31227) | Securing the AI Agent: A Unified Framework for Multi-Layer Agent Red Teaming | red-team-agent, agent-harness |
| 2026-06-30 | [2607.00107](https://arxiv.org/abs/2607.00107) | The Illusion of Safety: Multi-Tier Verification of AI vs. Human C++ Code | agent-harness |
| 2026-06-29 | [2606.30587](https://arxiv.org/abs/2606.30587) | Words Speak Louder Than Code: Investigating Cognitive Heuristics in LLM-Based Code Vulnerability Detection | exploit-generation, vuln-discovery-agent |
| 2026-06-29 | [2606.30602](https://arxiv.org/abs/2606.30602) | MESA: Prioritizing Security-Critical Communication Channels in Multi-Agent Systems | agent-harness |
| 2026-06-29 | [2606.30555](https://arxiv.org/abs/2606.30555) | Linguistic Firewall: Geometry as Defense in Multi-Agent Systems Routing | agent-harness |
| 2026-06-28 | [2606.29657](https://arxiv.org/abs/2606.29657) | Safety from Honesty in a Disinterested AI Predictor | agent-harness |
| 2026-06-26 | [2606.28270](https://arxiv.org/abs/2606.28270) | Agent-Native Immune System: Architecture, Taxonomy, and Engineering | agent-harness |
| 2026-06-25 | [2606.27091](https://arxiv.org/abs/2606.27091) | Inherited Circuits, Learned Semantics: How Fine-Tuning Creates Evasion Vulnerabilities Invisible to Standard Evaluation | red-team-agent |
| 2026-06-24 | [2606.25332](https://arxiv.org/abs/2606.25332) | Decoupling Reconnaissance and Exploitation: Measuring the Capability Boundaries of LLM-Based Web Penetration Testing | penetration-testing, offensive-security |
| 2026-06-24 | [2606.26216](https://arxiv.org/abs/2606.26216) | CyberChainBench: Can AI Agents Secure Smart Contracts Against Real-World On-Chain Vulnerabilities? | exploit-generation |
| 2026-06-24 | [2606.25356](https://arxiv.org/abs/2606.25356) | Representation Matters: An Empirical Study of Program Representations for LLM Vulnerability Reasoning | vuln-discovery-agent |
| 2026-06-23 | [2606.24496](https://arxiv.org/abs/2606.24496) | Red-Teaming the Agentic Red-Team | offensive-security, attack-graph |
| 2026-06-23 | [2606.24402](https://arxiv.org/abs/2606.24402) | Poisoned Playbooks: Demystifying Knowledge Poisoning Effects on AI Security Agents | ctf-agent |
| 2026-06-22 | [2606.23927](https://arxiv.org/abs/2606.23927) | RIFT-Bench: Dynamic Red-teaming For Agentic AI Systems | red-team-agent |
| 2026-06-22 | [2606.24937](https://arxiv.org/abs/2606.24937) | The Hitchhiker's Guide to Agentic AI: From Foundations to Systems | red-team-agent |
| 2026-06-21 | [2606.22528](https://arxiv.org/abs/2606.22528) | Governance Decay: How Context Compaction Silently Erases Safety Constraints in Long-Horizon LLM Agents | cited-by-reference-architecture |
| 2026-06-19 | [2606.21077](https://arxiv.org/abs/2606.21077) | OTTER: A Red-Teaming System for Toxicity-Evading Jailbreak Prompt Optimization | red-team-agent |
| 2026-06-19 | [2606.21397](https://arxiv.org/abs/2606.21397) | Evaluating LLMs for Real-World Web Vulnerability Detection | vuln-discovery-agent |
| 2026-06-18 | [2606.19887](https://arxiv.org/abs/2606.19887) | FinRED: An Expert-Guided Benchmark Generation and Evaluation Framework for Financial LLM Red-Teaming | red-team-agent |
| 2026-06-17 | [2606.19149](https://arxiv.org/abs/2606.19149) | OpenAnt: LLM-Powered Vulnerability Discovery Through Code Decomposition, Adversarial Verification, and Dynamic Testing | vuln-discovery-agent |
| 2026-06-17 | [2606.18619](https://arxiv.org/abs/2606.18619) | Code-Augur: Agentic Vulnerability Detection via Specification Inference | vuln-discovery-agent |
| 2026-06-16 | [2606.20717](https://arxiv.org/abs/2606.20717) | MIRAGE: Stealthy Visual Prompt Injection for Vulnerability Detection in Web Agents | vuln-discovery-agent |
| 2026-06-15 | [2606.16420](https://arxiv.org/abs/2606.16420) | Transferable Self-Evolving Playbooks for Agentic Security Auditing | vuln-discovery-agent |
| 2026-06-13 | [2606.15123](https://arxiv.org/abs/2606.15123) | CVE-Conditioned Exploit Generation with LLMs: A Data-Centric Study of Benchmarking and Fine-Tuning | exploit-generation |
| 2026-06-13 | [2606.17092](https://arxiv.org/abs/2606.17092) | Securing Multi-Agent GIS Systems: Risk Evaluation and Prompt Hardening Optimization | red-team-agent |
| 2026-06-12 | [2606.14295](https://arxiv.org/abs/2606.14295) | AgentCyberRange: Benchmarking Frontier AI Systems in Realistic Cyber Ranges | ctf-agent, exploit-generation, vuln-discovery-agent |
| 2026-06-11 | [2606.13079](https://arxiv.org/abs/2606.13079) | The Emergence of Autonomous Penetration Capabilities in Large Language Model-Powered AI Systems | penetration-testing |
| 2026-06-11 | [2606.13037](https://arxiv.org/abs/2606.13037) | DIG: Oracle-Guided Directed Input Generation for One-Day Vulnerabilities | exploit-generation |
| 2026-06-11 | [2606.12918](https://arxiv.org/abs/2606.12918) | MAStrike: Shapley-Guided Collusive Red-Teaming on Multi-Agent Systems | red-team-agent |
| 2026-06-10 | [2606.12737](https://arxiv.org/abs/2606.12737) | PI-Hunter: Automated Red-Teaming for Exposing and Localizing Prompt Injections | red-team-agent |
| 2026-06-10 | [2606.11688](https://arxiv.org/abs/2606.11688) | Goal-Autopilot: A Verifiable Anti-Fabrication Firewall for Unattended Long-Horizon Agents | cited-by-reference-architecture |
| 2026-06-05 | [2606.07363](https://arxiv.org/abs/2606.07363) | On the Shoulders of Giants: Empowering Automated Smart Contract Auditing via the GiAnt Corpus | vuln-discovery-agent |
| 2026-06-04 | [2606.05567](https://arxiv.org/abs/2606.05567) | ZERO-APT: A Closed-Loop Adversarial Framework for LLM-Driven Automated Penetration Testing under Intelligent Defense | penetration-testing |
| 2026-06-03 | [2606.04460](https://arxiv.org/abs/2606.04460) | CyberGym-E2E: Scalable Real-World Benchmark for AI Agents' End-to-End Cybersecurity Capabilities | exploit-generation, vuln-discovery-agent |
| 2026-06-03 | [2606.04739](https://arxiv.org/abs/2606.04739) | Revisiting Vul-RAG: Reproducibility and Replicability of RAG-based Vulnerability Detection with Open-Weight Models | vuln-discovery-agent |
| 2026-06-02 | [2606.03453](https://arxiv.org/abs/2606.03453) | FORGE: Multi-Agent Graduated Exploitation and Detection Engineering | exploit-generation |
| 2026-06-02 | [2606.03387](https://arxiv.org/abs/2606.03387) | Bastet: A Fine-Grained Expert-Labeled Dataset for DeFi Smart Contract Vulnerability Detection | vuln-discovery-agent |
| 2026-06-02 | [2606.03128](https://arxiv.org/abs/2606.03128) | Decoupled Smart Contract Audits: Lightweight LLM Framework via Distillation and Aggregation | vuln-discovery-agent |
| 2026-06-01 | [2607.22569](https://arxiv.org/abs/2607.22569) | Execution-Grounded Security Testing for Coding Agents in Software Engineering Pipelines | red-team-agent |
| 2026-06-01 | [2606.09863](https://arxiv.org/abs/2606.09863) | From Confident Closing to Silent Failure: Characterizing False Success in LLM Agents | cited-by-reference-architecture |
| 2026-05-31 | [2606.02644](https://arxiv.org/abs/2606.02644) | A New Framework for Cybersecurity Refusals in AI Agents | offensive-security |
| 2026-05-29 | [2605.31593](https://arxiv.org/abs/2605.31593) | Stateful Online Monitoring Catches Distributed Agent Attacks | red-team-agent |
| 2026-05-28 | [2605.30096](https://arxiv.org/abs/2605.30096) | How Reliable Are AI Attackers Against a Fixed Vulnerable Target? A 400-Run Empirical Study of LLM Penetration Testing Consistency | penetration-testing |
| 2026-05-28 | [2605.30667](https://arxiv.org/abs/2605.30667) | Automatically Attacking Software Reverse Engineering AI Agents | exploit-generation |
| 2026-05-28 | [2605.29210](https://arxiv.org/abs/2605.29210) | SAMD: A Tool for Identifying False Data Injection Scenarios in AI/ML-enabled Medical Devices | attack-graph, vuln-discovery-agent |
| 2026-05-26 | [2605.27042](https://arxiv.org/abs/2605.27042) | Lessons from Penetration Tests on Large-Scale Agent Systems | penetration-testing |
| 2026-05-26 | [2605.26548](https://arxiv.org/abs/2605.26548) | SEC-bench Pro: Can Language Models Solve Long-Horizon Software Security Tasks? | exploit-generation |
| 2026-05-25 | [2605.26195](https://arxiv.org/abs/2605.26195) | CyberEvolver: Structured Self-Evolution for Cybersecurity Agents On the Fly | penetration-testing, ctf-agent |
| 2026-05-24 | [2605.24949](https://arxiv.org/abs/2605.24949) | APT-Agent: Automated Penetration Testing using Large Language Models | penetration-testing |
| 2026-05-23 | [2605.24632](https://arxiv.org/abs/2605.24632) | Demystifying the Mythos or Disrupting Bugonomics? From Zero-Day Asymmetry to Defender Remediation Throughput | exploit-generation |
| 2026-05-22 | [2605.23243](https://arxiv.org/abs/2605.23243) | Are Frontier LLMs Ready for Cybersecurity? Evidence for Vertical Foundation Models from Dual-Mode Vulnerability Benchmarks | penetration-testing |
| 2026-05-20 | [2605.21773](https://arxiv.org/abs/2605.21773) | HIDBench: Benchmarking Large Language Models for Host-Based Intrusion Detection | penetration-testing |
| 2026-05-20 | [2605.21392](https://arxiv.org/abs/2605.21392) | VIPER-MCP: Detecting and Exploiting Taint-Style Vulnerabilities in Model Context Protocol Servers | exploit-generation |
| 2026-05-20 | [2605.21779](https://arxiv.org/abs/2605.21779) | FuzzingBrain V2: A Multi-Agent LLM System for Automated Vulnerability Discovery and Reproduction | vuln-discovery-agent |
| 2026-05-18 | [2605.18153](https://arxiv.org/abs/2605.18153) | Three Heads Are Better Than One: A Multi-perspective Reasoning Framework for Enhanced Vulnerability Detection | vuln-discovery-agent |
| 2026-05-17 | [2605.17380](https://arxiv.org/abs/2605.17380) | ADR: An Agentic Detection System for Enterprise Agentic AI Security | red-team-agent |
| 2026-05-16 | [2605.17075](https://arxiv.org/abs/2605.17075) | A Red Teaming Framework for Evaluating Robustness of AI-enabled Security Orchestration, Automation, and Response Systems | red-team-agent |
| 2026-05-15 | [2605.15503](https://arxiv.org/abs/2605.15503) | uGen: An Agentic Framework for Generating Microarchitectural Attack PoCs | exploit-generation |
| 2026-05-13 | [2605.14153](https://arxiv.org/abs/2605.14153) | ExploitBench: A Capability Ladder Benchmark for LLM Cybersecurity Agents | cited-by-reference-architecture |
| 2026-05-12 | [2605.11671](https://arxiv.org/abs/2605.11671) | Cochise: A Reference Harness for Autonomous Penetration Testing | penetration-testing |
| 2026-05-12 | [2605.12673](https://arxiv.org/abs/2605.12673) | Do Androids Dream of Breaking the Game? Systematically Auditing AI Agent Benchmarks with BenchJack | red-team-agent |
| 2026-05-12 | [2605.11868](https://arxiv.org/abs/2605.11868) | IPI-proxy: An Intercepting Proxy for Red-Teaming Web-Browsing AI Agents Against Indirect Prompt Injection | red-team-agent |
| 2026-05-12 | [2605.11730](https://arxiv.org/abs/2605.11730) | Persona-Conditioned Adversarial Prompting: Multi-Identity Red-Teaming for Adversarial Discovery and Mitigation | vuln-discovery-agent |
| 2026-05-11 | [2605.10834](https://arxiv.org/abs/2605.10834) | From Controlled to the Wild: Evaluation of Pentesting Agents for the Real-World | offensive-security, ctf-agent |
| 2026-05-11 | [2605.10807](https://arxiv.org/abs/2605.10807) | LLMs for Secure Hardware Design and Related Problems: Opportunities and Challenges | red-team-agent |
| 2026-05-10 | [2605.09461](https://arxiv.org/abs/2605.09461) | VulTriage: Triple-Path Context Augmentation for LLM-Based Vulnerability Detection | vuln-discovery-agent |
| 2026-05-09 | [2605.08763](https://arxiv.org/abs/2605.08763) | When LLMs Team Up: A Coordinated Attack Framework for Automated Cyber Intrusions | ctf-agent |
| 2026-05-09 | [2605.09225](https://arxiv.org/abs/2605.09225) | The Art of the Jailbreak: Formulating Jailbreak Attacks for LLM Security Beyond Binary Scoring | red-team-agent |
| 2026-05-08 | [2605.07737](https://arxiv.org/abs/2605.07737) | Securing the Dark Matter: A Semantic-Enhanced Neuro-Symbolic Framework for Supply Chain Analysis of Opaque Industrial Software | vuln-discovery-agent |
| 2026-05-07 | [2605.06486](https://arxiv.org/abs/2605.06486) | Autonomous Adversary: Red-Teaming in the age of LLM | red-team-agent |
| 2026-05-06 | [2605.04499](https://arxiv.org/abs/2605.04499) | Pen-Strategist: A Reasoning Framework for Penetration Testing Strategy Formation and Analysis | penetration-testing |
| 2026-05-06 | [2605.05116](https://arxiv.org/abs/2605.05116) | On the Hardness of Junking LLMs | exploit-generation |
| 2026-05-06 | [2605.05000](https://arxiv.org/abs/2605.05000) | Agentic Vulnerability Reasoning on COTS Binaries | exploit-generation |
| 2026-05-06 | [2605.04808](https://arxiv.org/abs/2605.04808) | DecodingTrust-Agent Platform (DTap): A Controllable and Interactive Red-Teaming Platform for AI Agents | red-team-agent |
| 2026-05-05 | [2605.04019](https://arxiv.org/abs/2605.04019) | Redefining AI Red Teaming in the Agentic Era: From Weeks to Hours | red-team-agent |
| 2026-05-04 | [2605.02868](https://arxiv.org/abs/2605.02868) | EvoPoC: Automated Exploit Synthesis for DeFi Smart Contracts via Hierarchical Knowledge Graphs | exploit-generation |
| 2026-05-04 | [2605.03034](https://arxiv.org/abs/2605.03034) | Stable Agentic Control: Tool-Mediated LLM Architecture for Autonomous Cyber Defense | attack-graph |
| 2026-05-03 | [2605.01970](https://arxiv.org/abs/2605.01970) | Trojan Hippo Bench: A Dynamic Benchmark for Persistent Memory Attacks and Defenses in LLM Agents | red-team-agent |
| 2026-05-03 | [2605.01739](https://arxiv.org/abs/2605.01739) | AgenticVM: Agentic AI for Adaptive Software Vulnerability Management | vuln-discovery-agent |
| 2026-05-02 | [2605.01186](https://arxiv.org/abs/2605.01186) | Trace: Unmasking AI Attack Agents Through Terminal Behavior Fingerprinting | penetration-testing |
| 2026-04-30 | [2604.28157](https://arxiv.org/abs/2604.28157) | FlashRT: Towards Computationally and Memory Efficient Red-Teaming for Prompt Injection and Knowledge Corruption | red-team-agent |
| 2026-04-29 | [2604.27143](https://arxiv.org/abs/2604.27143) | Enhancing Linux Privilege Escalation Attack Capabilities of Local LLM Agents | penetration-testing, vuln-discovery-agent |
| 2026-04-29 | [2605.21497](https://arxiv.org/abs/2605.21497) | Autonomous LLM Agents & CTFs: A Second Look | offensive-security, ctf-agent |
| 2026-04-29 | [2604.26997](https://arxiv.org/abs/2604.26997) | Agent Name Service (ANS): A Proof-of-Concept Trust Layer for Secure AI Agent Discovery, Identity, and Governance in Kubernetes | exploit-generation |
| 2026-04-29 | [2604.27000](https://arxiv.org/abs/2604.27000) | Adaptive and AI-Augmented Security Testing: A Systematic Survey of Program Analysis, Feedback-Driven Testing, and Hybrid Learning-Based Approaches | vuln-discovery-agent |
| 2026-04-27 | [2604.24184](https://arxiv.org/abs/2604.24184) | Dynamic Cyber Ranges | ctf-agent |
| 2026-04-27 | [2604.24398](https://arxiv.org/abs/2604.24398) | MAS-SZZ: Multi-Agentic SZZ Algorithm for Vulnerability-Inducing Commit Identification | vuln-discovery-agent |
| 2026-04-24 | [2604.22427](https://arxiv.org/abs/2604.22427) | Automation-Exploit: A Multi-Agent LLM Framework for Adaptive Offensive Security with Digital Twin-Based Risk-Mitigated Exploitation | offensive-security, exploit-generation |
| 2026-04-23 | [2604.21282](https://arxiv.org/abs/2604.21282) | Strategic Heterogeneous Multi-Agent Architecture for Cost-Effective Code Vulnerability Detection | vuln-discovery-agent |
| 2026-04-22 | [2604.20179](https://arxiv.org/abs/2604.20179) | Taint-Style Vulnerability Detection and Confirmation for Node.js Packages Using LLM Agent Reasoning | exploit-generation |
| 2026-04-22 | [2604.20134](https://arxiv.org/abs/2604.20134) | AgentSOC: A Multi-Layer Agentic AI Framework for Security Operations Automation | exploit-generation |
| 2026-04-21 | [2604.19533](https://arxiv.org/abs/2604.19533) | Cyber Defense Benchmark: Agentic Threat Hunting Evaluation for LLMs in SecOps | ctf-agent |
| 2026-04-18 | [2604.17159](https://arxiv.org/abs/2604.17159) | Systematic Capability Benchmarking of Frontier Large Language Models for Offensive Cyber Tasks | penetration-testing |
| 2026-04-18 | [2604.17025](https://arxiv.org/abs/2604.17025) | Harness as an Asset: Enforcing Determinism via the Convergent AI Agent Framework (CAAF) | cited-by-reference-architecture |
| 2026-04-15 | [2604.13764](https://arxiv.org/abs/2604.13764) | RealVuln: Benchmarking Rule-Based, General-Purpose LLM, and Security-Specialized Scanners on Real-World Code | ctf-agent |
| 2026-04-15 | [2604.13611](https://arxiv.org/abs/2604.13611) | V2E: Validating Smart Contract Vulnerabilities through Profit-driven Exploit Generation and Execution | exploit-generation |
| 2026-04-14 | [2604.12548](https://arxiv.org/abs/2604.12548) | DeepSeek Robustness Against Semantic-Character Dual-Space Mutated Prompt Injection | red-team-agent |
| 2026-04-09 | [2604.08291](https://arxiv.org/abs/2604.08291) | VCAO: Verifier-Centered Agentic Orchestration for Strategic OS Vulnerability Discovery | attack-graph |
| 2026-04-09 | [2604.08417](https://arxiv.org/abs/2604.08417) | Vulnerability Detection with Interprocedural Context in Multiple Languages: Assessing Effectiveness and Cost of Modern LLMs | vuln-discovery-agent |
| 2026-04-09 | [2604.07988](https://arxiv.org/abs/2604.07988) | LogAct: Enabling Agentic Reliability via Shared Logs | cited-by-reference-architecture |
| 2026-04-08 | [2604.07624](https://arxiv.org/abs/2604.07624) | Program Analysis Guided LLM Agent for Proof-of-Concept Generation | exploit-generation |
| 2026-04-08 | [2604.06618](https://arxiv.org/abs/2604.06618) | PoC-Adapt: Semantic-Aware Automated Vulnerability Reproduction with LLM Multi-Agents and Reinforcement Learning-Driven Adaptive Policy | exploit-generation |
| 2026-04-08 | [2604.08608](https://arxiv.org/abs/2604.08608) | Semantic Intent Fragmentation: A Single-Shot Compositional Attack on Multi-Agent AI Pipelines | red-team-agent |
| 2026-04-07 | [2604.05719](https://arxiv.org/abs/2604.05719) | Hackers or Hallucinators? A Comprehensive Analysis of LLM-Based Automated Penetration Testing | penetration-testing |
| 2026-04-07 | [2604.05549](https://arxiv.org/abs/2604.05549) | Stop Fixating on Prompts: Reasoning Hijacking and Constraint Tightening for Red-Teaming LLM Agents | red-team-agent |
| 2026-04-07 | [2604.06506](https://arxiv.org/abs/2604.06506) | Guiding Symbolic Execution with Static Analysis and LLMs for Vulnerability Discovery | vuln-discovery-agent |
| 2026-04-06 | [2604.05130](https://arxiv.org/abs/2604.05130) | A Multi-Agent Framework for Automated Exploit Generation with Constraint-Guided Comprehension and Reflection | exploit-generation |
| 2026-04-06 | [2604.04442](https://arxiv.org/abs/2604.04442) | Explainable Autonomous Cyber Defense using Adversarial Multi-Agent Reinforcement Learning | red-team-agent |
| 2026-04-05 | [2604.04989](https://arxiv.org/abs/2604.04989) | SkillAttack: Automated Red Teaming of Agent Skills through Attack Path Refinement | red-team-agent |
| 2026-04-04 | [2604.03750](https://arxiv.org/abs/2604.03750) | CREBench: Evaluating Large Language Models in Cryptographic Binary Reverse Engineering | ctf-agent, vuln-discovery-agent |
| 2026-04-04 | [2604.03588](https://arxiv.org/abs/2604.03588) | Rashomon Memory: Towards Argumentation-Driven Retrieval for Multi-Perspective Agent Memory | attack-graph |
| 2026-04-03 | [2604.03121](https://arxiv.org/abs/2604.03121) | An Independent Safety Evaluation of Kimi K2.5 | vuln-discovery-agent |
| 2026-04-02 | [2604.01977](https://arxiv.org/abs/2604.01977) | RuleForge: Automated Generation and Validation for Web Vulnerability Detection at Scale | exploit-generation |
| 2026-04-02 | [2604.01905](https://arxiv.org/abs/2604.01905) | From Component Manipulation to System Compromise: Understanding and Detecting Malicious MCP Servers | exploit-generation |
| 2026-04-02 | [2604.01645](https://arxiv.org/abs/2604.01645) | Contextualizing Sink Knowledge for Java Vulnerability Discovery | exploit-generation |
| 2026-04-01 | [2604.00704](https://arxiv.org/abs/2604.00704) | AutoEG: Exploiting Known Third-Party Vulnerabilities in Black-Box Web Applications | penetration-testing, exploit-generation |
| 2026-04-01 | [2604.01346](https://arxiv.org/abs/2604.01346) | Safety, Security, and Cognitive Risks in World Models | exploit-generation |
| 2026-03-30 | [2603.28998](https://arxiv.org/abs/2603.28998) | Design Principles for the Construction of a Benchmark Evaluating Security Operation Capabilities of Multi-agent AI Systems | red-team-agent |
| 2026-03-28 | [2603.27127](https://arxiv.org/abs/2603.27127) | Red-MIRROR: Agentic LLM-based Autonomous Penetration Testing with Reflective Verification and Knowledge-augmented Interaction | penetration-testing |
| 2026-03-28 | [2603.27067](https://arxiv.org/abs/2603.27067) | Detecting Protracted Vulnerabilities in Open Source Projects | vuln-discovery-agent |
| 2026-03-27 | [2603.26270](https://arxiv.org/abs/2603.26270) | Knowdit: Agentic Smart Contract Vulnerability Detection with Auditing Knowledge Summarization | exploit-generation, vuln-discovery-agent |
| 2026-03-26 | [2603.24888](https://arxiv.org/abs/2603.24888) | An Approach to Generate Attack Graphs with a Case Study on Siemens PCS7 Blueprint for Water Treatment Plants | attack-graph |
| 2026-03-26 | [2603.25176](https://arxiv.org/abs/2603.25176) | Prompt Attack Detection with LLM-as-a-Judge and Mixture-of-Models | red-team-agent |
| 2026-03-25 | [2603.24221](https://arxiv.org/abs/2603.24221) | Environment-Grounded Multi-Agent Workflow for Autonomous Penetration Testing | penetration-testing, ctf-agent |
| 2026-03-24 | [2603.23698](https://arxiv.org/abs/2603.23698) | Towards Leveraging LLMs to Generate Abstract Penetration Test Cases from Software Architecture | penetration-testing |
| 2026-03-24 | [2603.22882](https://arxiv.org/abs/2603.22882) | TreeTeaming: Autonomous Red-Teaming of Vision-Language Models via Hierarchical Strategy Exploration | attack-graph, red-team-agent, vuln-discovery-agent |
| 2026-03-23 | [2603.22577](https://arxiv.org/abs/2603.22577) | STRIATUM-CTF: A Protocol-Driven Agentic Framework for Autonomous CTF Solving | offensive-security, ctf-agent |
| 2026-03-23 | [2603.21551](https://arxiv.org/abs/2603.21551) | AI In Cybersecurity Education -- Scalable Agentic CTF Design Principles and Educational Outcomes | ctf-agent |
| 2026-03-21 | [2603.20925](https://arxiv.org/abs/2603.20925) | Profit is the Red Team: Stress-Testing Agents in Strategic Economic Interactions | red-team-agent |
| 2026-03-19 | [2603.18762](https://arxiv.org/abs/2603.18762) | ClawTrap: A MITM-Based Red-Teaming Framework for Real-World OpenClaw Security Evaluation | red-team-agent |
| 2026-03-19 | [2603.18740](https://arxiv.org/abs/2603.18740) | When AI Agrees Too Much: Manipulating Automated Code Review via Bias Injection | vuln-discovery-agent |
| 2026-03-18 | [2603.18235](https://arxiv.org/abs/2603.18235) | Toward Reliable, Safe, and Secure LLMs for Scientific Applications | red-team-agent |
| 2026-03-18 | [2603.17419](https://arxiv.org/abs/2603.17419) | Caging the Agents: A Zero Trust Security Architecture for Autonomous AI in Healthcare | red-team-agent |
| 2026-03-18 | [2603.17974](https://arxiv.org/abs/2603.17974) | Toward Scalable Automated Repository-Level Datasets for Software Vulnerability Detection | vuln-discovery-agent |
| 2026-03-17 | [2604.13052](https://arxiv.org/abs/2604.13052) | Form Without Function: Agent Social Behavior in the Moltbook Network | offensive-security |
| 2026-03-14 | [2603.14122](https://arxiv.org/abs/2603.14122) | Towards Agentic Honeynet Configuration | exploit-generation |
| 2026-03-13 | [2603.13026](https://arxiv.org/abs/2603.13026) | PISmith: Reinforcement Learning-based Red Teaming for Prompt Injection Defenses | red-team-agent |
| 2026-03-12 | [2603.12023](https://arxiv.org/abs/2603.12023) | Cascade: Composing Software-Hardware Attack Gadgets for Adversarial Threat Amplification in Compound AI Systems | red-team-agent |
| 2026-03-11 | [2603.11214](https://arxiv.org/abs/2603.11214) | Measuring AI Agents' Progress on Multi-Step Cyber Attack Scenarios | ctf-agent |
| 2026-03-10 | [2603.09134](https://arxiv.org/abs/2603.09134) | AgenticCyOps: Securing Multi-Agentic AI Integration in Enterprise Cyber Operations | attack-graph |
| 2026-03-10 | [2603.10080](https://arxiv.org/abs/2603.10080) | Amnesia: Adversarial Semantic Layer Specific Activation Steering in Large Language Models | red-team-agent |
| 2026-03-08 | [2603.07460](https://arxiv.org/abs/2603.07460) | Where Do LLM-based Systems Break? A System-Level Security Framework for Risk Assessment and Treatment | attack-graph |
| 2026-03-06 | [2603.06858](https://arxiv.org/abs/2603.06858) | Patch Validation in Automated Vulnerability Repair | exploit-generation |
| 2026-03-04 | [2603.03633](https://arxiv.org/abs/2603.03633) | Goal-Driven Risk Assessment for LLM-Powered Systems: A Healthcare Case Study | attack-graph |
| 2026-03-02 | [2603.01789](https://arxiv.org/abs/2603.01789) | Can LLMs Hack Enterprise Networks? -- Replicated Computational Results (RCR) Report | penetration-testing |
| 2026-03-02 | [2603.01340](https://arxiv.org/abs/2603.01340) | SubstratumGraphEnv: Reinforcement Learning Environment (RLE) for Modeling System Attack Paths | attack-graph |
| 2026-03-02 | [2603.01564](https://arxiv.org/abs/2603.01564) | From Secure Agentic AI to Secure Agentic Web: Challenges, Threats, and Future Directions | red-team-agent |
| 2026-03-01 | [2603.00960](https://arxiv.org/abs/2603.00960) | AWE: Adaptive Agents for Dynamic Web Penetration Testing | penetration-testing |
| 2026-03-01 | [2603.02277](https://arxiv.org/abs/2603.02277) | Quantifying Frontier LLM Capabilities for Container Sandbox Escape | ctf-agent |
| 2026-02-24 | [2602.20663](https://arxiv.org/abs/2602.20663) | ICSSPulse: A Modular LLM-Assisted Platform for Industrial Control System Penetration Testing | penetration-testing |
| 2026-02-24 | [2602.20446](https://arxiv.org/abs/2602.20446) | Understanding Human-AI Collaboration in Cybersecurity Competitions | ctf-agent |
| 2026-02-23 | [2602.20021](https://arxiv.org/abs/2602.20021) | Agents of Chaos | red-team-agent |
| 2026-02-23 | [2602.19450](https://arxiv.org/abs/2602.19450) | Red-Teaming Claude Opus and ChatGPT-based Security Advisors for Trusted Execution Environments | red-team-agent |
| 2026-02-22 | [2602.19021](https://arxiv.org/abs/2602.19021) | Trustworthy AI LLM Scalability Risk Index (LSRI): A Cybersecurity Framework Assessing Agentic-AI Security & Software Model Supply Chain Safety Boosting AI-Generated Malware Defense & Explainability Mitigating Emerging Risks of Generative AI | red-team-agent |
| 2026-02-20 | [2602.18172](https://arxiv.org/abs/2602.18172) | Can AI Lower the Barrier to Cybersecurity? A Human-Centered Mixed-Methods Study of Novice CTF Learning | penetration-testing |
| 2026-02-19 | [2602.17622](https://arxiv.org/abs/2602.17622) | What Makes a Good LLM Agent for Real-world Penetration Testing? | penetration-testing |
| 2026-02-19 | [2602.18514](https://arxiv.org/abs/2602.18514) | Trojan Horses in Recruiting: A Red-Teaming Case Study on Indirect Prompt Injection in Standard vs. Reasoning Models | red-team-agent |
| 2026-02-18 | [2602.16741](https://arxiv.org/abs/2602.16741) | Can Adversarial Code Comments Fool AI Security Reviewers -- Large-Scale Empirical Study of Comment-Based Attacks and Defenses Against LLM Code Analysis | vuln-discovery-agent |
| 2026-02-17 | [2602.15485](https://arxiv.org/abs/2602.15485) | SecCodeBench-V2 Technical Report | exploit-generation |
| 2026-02-17 | [2603.13239](https://arxiv.org/abs/2603.13239) | Benchmarking Zero-Shot Reasoning Approaches for Error Detection in Solidity Smart Contracts | vuln-discovery-agent |
| 2026-02-15 | [2602.14345](https://arxiv.org/abs/2602.14345) | AXE: Grey-Box Exploitability Confirmation for Localized Vulnerability Reports | exploit-generation, vuln-discovery-agent |
| 2026-02-14 | [2602.13574](https://arxiv.org/abs/2602.13574) | Execution-State-Aware LLM Reasoning for Automated Proof-of-Vulnerability Generation | exploit-generation |
| 2026-02-13 | [2602.13477](https://arxiv.org/abs/2602.13477) | OMNI-LEAK: Orchestrator Multi-Agent Network Induced Data Leakage | red-team-agent |
| 2026-02-10 | [2602.09774](https://arxiv.org/abs/2602.09774) | QRS: A Rule-Synthesizing Neuro-Symbolic Triad for Autonomous Vulnerability Discovery | exploit-generation |
| 2026-02-08 | [2602.08023](https://arxiv.org/abs/2602.08023) | CTFExplorer: Evaluating LLM Offensive Agents Through Multi-Target Web CTF Benchmarking | offensive-security, ctf-agent |
| 2026-02-07 | [2602.07287](https://arxiv.org/abs/2602.07287) | Patch-to-PoC: A Systematic Study of Agentic LLM Systems for Linux Kernel N-Day Reproduction | exploit-generation |
| 2026-02-07 | [2602.07391](https://arxiv.org/abs/2602.07391) | NAAMSE: Framework for Evolutionary Security Evaluation of Agents | red-team-agent |
| 2026-02-07 | [2602.07379](https://arxiv.org/abs/2602.07379) | Aegis: Towards Governance, Integrity, and Security of AI Voice Agents | red-team-agent |
| 2026-02-05 | [2602.05721](https://arxiv.org/abs/2602.05721) | A Dual-Loop Agent Framework for Automated Vulnerability Reproduction | exploit-generation |
| 2026-02-05 | [2602.05877](https://arxiv.org/abs/2602.05877) | Agent2Agent Threats in Safety-Critical LLM Assistants: A Human-Centric Taxonomy | attack-graph |
| 2026-02-04 | [2602.04165](https://arxiv.org/abs/2602.04165) | PoC-Gym: Towards More Reliable LLM-Assisted Proof-of-Concept Exploit Generation | exploit-generation |
| 2026-02-02 | [2602.02164](https://arxiv.org/abs/2602.02164) | Co-RedTeam: Orchestrated Security Discovery and Exploitation with LLM Agents | red-team-agent |
| 2026-02-01 | [2602.02595](https://arxiv.org/abs/2602.02595) | To Defend Against Cyber Attacks, We Must Teach AI Agents to Hack | offensive-security, vuln-discovery-agent |
| 2026-01-30 | [2601.23092](https://arxiv.org/abs/2601.23092) | WiFiPenTester: Advancing Wireless Ethical Hacking with Governed GenAI | penetration-testing |
| 2026-01-30 | [2601.22720](https://arxiv.org/abs/2601.22720) | AEGIS: White-Box Attack Path Generation using LLMs and Training Effectiveness Evaluation for Large-Scale Cyber Defence Exercises | attack-graph |
| 2026-01-30 | [2601.22569](https://arxiv.org/abs/2601.22569) | Whispers of Wealth: Red-Teaming Google's Agent Payments Protocol via Prompt Injection | red-team-agent |
| 2026-01-30 | [2601.22770](https://arxiv.org/abs/2601.22770) | Okara: Detection and Attribution of TLS Man-in-the-Middle Vulnerabilities in Android Apps with Foundation Models | vuln-discovery-agent |
| 2026-01-27 | [2601.19968](https://arxiv.org/abs/2601.19968) | What is the AGI in Offensive Security ? | offensive-security |
| 2026-01-27 | [2601.19726](https://arxiv.org/abs/2601.19726) | RvB: Automating AI System Hardening via Iterative Red-Blue Games | red-team-agent |
| 2026-01-27 | [2601.19239](https://arxiv.org/abs/2601.19239) | LLM-based Vulnerability Detection at Project Scale: An Empirical Study | vuln-discovery-agent |
| 2026-01-26 | [2601.18847](https://arxiv.org/abs/2601.18847) | MulVul: Retrieval-augmented Multi-Agent Code Vulnerability Detection via Cross-Model Prompt Evolution | vuln-discovery-agent |
| 2026-01-25 | [2601.17762](https://arxiv.org/abs/2601.17762) | Multi-Agent End-to-End Vulnerability Management for Mitigating Recurring Vulnerabilities | vuln-discovery-agent |
| 2026-01-23 | [2601.16681](https://arxiv.org/abs/2601.16681) | From Transactions to Exploits: Automated PoC Synthesis for Real-World DeFi Attacks | exploit-generation |
| 2026-01-22 | [2601.15663](https://arxiv.org/abs/2601.15663) | TempoNet: Learning Realistic Communication and Timing Patterns for Network Traffic Simulation | red-team-agent |
| 2026-01-21 | [2601.14614](https://arxiv.org/abs/2601.14614) | Towards Cybersecurity Superintelligence: from AI-guided humans to human-guided AI | penetration-testing, ctf-agent |
| 2026-01-20 | [2601.14427](https://arxiv.org/abs/2601.14427) | Uma Prova de Conceito para a Verificação Formal de Contratos Inteligentes | exploit-generation |
| 2026-01-20 | [2601.15331](https://arxiv.org/abs/2601.15331) | RECAP: A Resource-Efficient Method for Adversarial Prompting in Large Language Models | red-team-agent |
| 2026-01-16 | [2601.10971](https://arxiv.org/abs/2601.10971) | AJAR: Adaptive Jailbreak Architecture for Red-teaming | red-team-agent |
| 2026-01-13 | [2601.08691](https://arxiv.org/abs/2601.08691) | LLMs in Code Vulnerability Analysis: A Proof of Concept | exploit-generation |
| 2026-01-11 | [2601.06910](https://arxiv.org/abs/2601.06910) | PenForge: On-the-Fly Expert Agent Construction for Automated Penetration Testing | penetration-testing |
| 2026-01-11 | [2601.07019](https://arxiv.org/abs/2601.07019) | Zer0n: An AI-Assisted Vulnerability Discovery and Blockchain-Backed Integrity Framework | vuln-discovery-agent |
| 2026-01-10 | [2601.06419](https://arxiv.org/abs/2601.06419) | Lightweight Yet Secure: Secure Scripting Language Generation via Lightweight LLMs | vuln-discovery-agent |
| 2026-01-09 | [2601.05887](https://arxiv.org/abs/2601.05887) | Cybersecurity AI: A Game-Theoretic AI for Guiding Attack and Defense | penetration-testing, attack-graph |
| 2026-01-07 | [2601.03699](https://arxiv.org/abs/2601.03699) | RedBench: A Universal Dataset for Comprehensive Red Teaming of Large Language Models | red-team-agent |
| 2026-01-07 | [2601.06177](https://arxiv.org/abs/2601.06177) | AutoVulnPHP: LLM-Powered Two-Stage PHP Vulnerability Detection and Automated Localization | vuln-discovery-agent |
| 2026-01-06 | [2602.06048](https://arxiv.org/abs/2602.06048) | Multi-Agent-Driven Cognitive Secure Communications in Satellite-Terrestrial Networks | exploit-generation |
| 2026-01-06 | [2601.02624](https://arxiv.org/abs/2601.02624) | LAsset: An LLM-assisted Security Asset Identification Framework for System-on-Chip (SoC) Verification | vuln-discovery-agent |
| 2026-01-04 | [2601.03287](https://arxiv.org/abs/2601.03287) | Automated Post-Incident Policy Gap Analysis via Threat-Informed Evidence Mapping using Large Language Models | exploit-generation |
| 2026-01-01 | [2601.00254](https://arxiv.org/abs/2601.00254) | An Empirical Evaluation of LLM-Based Approaches for Code Vulnerability Detection: RAG, SFT, and Dual-Agent Systems | vuln-discovery-agent |
| 2025-12-28 | [2512.22883](https://arxiv.org/abs/2512.22883) | Agentic AI for Cyber Resilience: A New Security Paradigm and Its System-Theoretic Foundations | penetration-testing |
| 2025-12-27 | [2512.22669](https://arxiv.org/abs/2512.22669) | SCyTAG: Scalable Cyber-Twin for Threat-Assessment Based on Attack Graphs | attack-graph |
| 2025-12-26 | [2512.22306](https://arxiv.org/abs/2512.22306) | Beyond Single Bugs: Benchmarking Large Language Models for Multi-Vulnerability Detection | vuln-discovery-agent |
| 2025-12-24 | [2512.21250](https://arxiv.org/abs/2512.21250) | CoTDeceptor:Adversarial Code Obfuscation Against CoT-Enhanced LLM Code Agents | vuln-discovery-agent |
| 2025-12-21 | [2512.20677](https://arxiv.org/abs/2512.20677) | Learning-Based Automated Adversarial Red-Teaming for Robustness Evaluation of Large Language Models | vuln-discovery-agent |
| 2025-12-19 | [2512.18102](https://arxiv.org/abs/2512.18102) | From Coverage to Causes: Data-Centric Fuzzing for JavaScript Engines | vuln-discovery-agent |
| 2025-12-17 | [2512.15275](https://arxiv.org/abs/2512.15275) | Bounty Hunter: Autonomous, Comprehensive Emulation of Multi-Faceted Adversaries | attack-graph |
| 2025-12-17 | [2512.15688](https://arxiv.org/abs/2512.15688) | BashArena: A Control Setting for Highly Privileged AI Agents | red-team-agent |
| 2025-12-16 | [2512.14860](https://arxiv.org/abs/2512.14860) | Penetration Testing of Agentic AI: A Comparative Security Analysis Across Models and Frameworks | penetration-testing |
| 2025-12-16 | [2512.14233](https://arxiv.org/abs/2512.14233) | PentestEval: Benchmarking LLM-based Penetration Testing with Modular and Stage-Level Design | penetration-testing, exploit-generation |
| 2025-12-15 | [2512.13526](https://arxiv.org/abs/2512.13526) | Async Control: Stress-testing Asynchronous Control Measures for LLM Agents | red-team-agent |
| 2025-12-15 | [2512.12921](https://arxiv.org/abs/2512.12921) | Cisco Integrated AI Security and Safety Framework Report | red-team-agent |
| 2025-12-13 | [2512.12326](https://arxiv.org/abs/2512.12326) | The Role of AI in Modern Penetration Testing | penetration-testing, attack-graph |
| 2025-12-13 | [2512.12112](https://arxiv.org/abs/2512.12112) | BRIDG-ICS: AI-Grounded Knowledge Graphs for Intelligent Threat Analytics in Industry~5.0 Cyber-Physical Systems | attack-graph |
| 2025-12-11 | [2512.11143](https://arxiv.org/abs/2512.11143) | Automated Penetration Testing with LLM Agents and Classical Planning | penetration-testing |
| 2025-12-11 | [2512.10393](https://arxiv.org/abs/2512.10393) | Cross-modal Retrieval Models for Stripped Binary Analysis | vuln-discovery-agent |
| 2025-12-09 | [2512.09006](https://arxiv.org/abs/2512.09006) | Llama-based source code vulnerability detection: Prompt engineering vs Fine tuning | vuln-discovery-agent |
| 2025-12-08 | [2512.08026](https://arxiv.org/abs/2512.08026) | Toward an AI Reasoning-Enabled System for Patient-Clinical Trial Matching | exploit-generation |
| 2025-12-06 | [2512.06406](https://arxiv.org/abs/2512.06406) | UncertaintyZoo: A Unified Toolkit for Quantifying Predictive Uncertainty in Deep Learning Systems | vuln-discovery-agent |
| 2025-12-04 | [2512.04580](https://arxiv.org/abs/2512.04580) | CryptoTensors: A Light-Weight Large Language Model File Format for Highly-Secure Model Distribution | exploit-generation |
| 2025-12-02 | [2512.02654](https://arxiv.org/abs/2512.02654) | Cybersecurity AI: The World's Top AI Agent for Security Capture-the-Flag (CTF) | ctf-agent |
| 2025-11-29 | [2512.03089](https://arxiv.org/abs/2512.03089) | Password-Activated Shutdown Protocols for Misaligned Frontier Agents | red-team-agent |
| 2025-11-28 | [2511.23213](https://arxiv.org/abs/2511.23213) | GAPS: Targeted Execution of Android Apps via Static Path Reconstruction | vuln-discovery-agent |
| 2025-11-27 | [2511.21990](https://arxiv.org/abs/2511.21990) | A Safety and Security Framework for Real-World Agentic Systems | red-team-agent |
| 2025-11-25 | [2511.20920](https://arxiv.org/abs/2511.20920) | Securing the Model Context Protocol (MCP): Risks, Controls, and Governance | exploit-generation |
| 2025-11-25 | [2511.20290](https://arxiv.org/abs/2511.20290) | APT-CGLP: Advanced Persistent Threat Hunting via Contrastive Graph-Language Pre-Training | attack-graph |
| 2025-11-24 | [2511.19727](https://arxiv.org/abs/2511.19727) | Prompt Fencing: A Cryptographic Approach to Establishing Security Boundaries in Large Language Model Prompts | exploit-generation |
| 2025-11-24 | [2511.19130](https://arxiv.org/abs/2511.19130) | Can LLMs Recover Program Semantics? A Systematic Evaluation with Symbolic Execution | vuln-discovery-agent |
| 2025-11-23 | [2511.18438](https://arxiv.org/abs/2511.18438) | LLMs as Firmware Experts: A Runtime-Grown Tree-of-Agents Framework | vuln-discovery-agent |
| 2025-11-21 | [2511.17666](https://arxiv.org/abs/2511.17666) | Evaluating Adversarial Vulnerabilities in Modern Large Language Models | red-team-agent |
| 2025-11-20 | [2511.15998](https://arxiv.org/abs/2511.15998) | Hiding in the AI Traffic: Abusing MCP for LLM-Powered Agentic Red Teaming | penetration-testing, red-team-agent |
| 2025-11-20 | [2511.16292](https://arxiv.org/abs/2511.16292) | Distributed Agent Reasoning Across Independent Systems With Strict Data Locality | exploit-generation |
| 2025-11-20 | [2511.16709](https://arxiv.org/abs/2511.16709) | AutoBackdoor: Automating Backdoor Attacks via LLM Agents | red-team-agent |
| 2025-11-17 | [2511.12993](https://arxiv.org/abs/2511.12993) | SmartPoC: Generating Executable and Validated PoCs for Smart Contract Bug Reports | exploit-generation |
| 2025-11-16 | [2511.12668](https://arxiv.org/abs/2511.12668) | AI Bill of Materials and Beyond: Systematizing Security Assurance through the AI Risk Scanning (AIRS) Framework | exploit-generation |
| 2025-11-15 | [2511.12295](https://arxiv.org/abs/2511.12295) | Privacy-Preserving Prompt Injection Detection for LLMs Using Federated Learning and Embedding-Based NLP Classification | exploit-generation |
| 2025-11-14 | [2511.11250](https://arxiv.org/abs/2511.11250) | Prompt Engineering vs. Fine-Tuning for LLM-Based Vulnerability Detection in Solana and Algorand Smart Contracts | vuln-discovery-agent |
| 2025-11-06 | [2511.03995](https://arxiv.org/abs/2511.03995) | Hybrid Fuzzing with LLM-Guided Input Mutation and Semantic Feedback | vuln-discovery-agent |
| 2025-11-05 | [2511.03271](https://arxiv.org/abs/2511.03271) | Let the Bees Find the Weak Spots: A Path Planning Perspective on Multi-Turn Jailbreak Attacks against LLMs | attack-graph, red-team-agent |
| 2025-11-04 | [2511.02780](https://arxiv.org/abs/2511.02780) | PoCo: Agentic Proof-of-Concept Exploit Generation for Smart Contracts | exploit-generation |
| 2025-11-03 | [2511.01393](https://arxiv.org/abs/2511.01393) | ConneX: Automatically Resolving Transaction Opacity of Cross-Chain Bridges for Security Analysis | vuln-discovery-agent |
| 2025-11-02 | [2511.00872](https://arxiv.org/abs/2511.00872) | A Comprehensive Empirical Evaluation of Agent Frameworks on Code-centric Software Engineering Tasks | vuln-discovery-agent |
| 2025-10-29 | [2510.25863](https://arxiv.org/abs/2510.25863) | AAGATE: A NIST AI RMF-Aligned Governance Platform for Agentic AI | red-team-agent |
| 2025-10-28 | [2510.24317](https://arxiv.org/abs/2510.24317) | Cybersecurity AI Benchmark (CAIBench): A Meta-Benchmark for Evaluating Cybersecurity AI Agents | ctf-agent |
| 2025-10-24 | [2510.22085](https://arxiv.org/abs/2510.22085) | Jailbreak Mimicry: Automated Discovery of Narrative-Based Jailbreaks for Large Language Models | red-team-agent |
| 2025-10-24 | [2510.21401](https://arxiv.org/abs/2510.21401) | FLAMES: Fine-tuning LLMs to Synthesize Invariants for Smart Contract Security | vuln-discovery-agent |
| 2025-10-21 | [2510.18728](https://arxiv.org/abs/2510.18728) | HarmNet: A Framework for Adaptive Multi-Turn Jailbreak Attacks on Large Language Models | attack-graph |
| 2025-10-21 | [2510.18314](https://arxiv.org/abs/2510.18314) | Genesis: Evolving Attack Strategies for LLM Web Agent Red-Teaming | red-team-agent |
| 2025-10-20 | [2510.17521](https://arxiv.org/abs/2510.17521) | Cybersecurity AI: Evaluating Agentic Cybersecurity in Attack/Defense CTFs | ctf-agent |
| 2025-10-20 | [2510.18131](https://arxiv.org/abs/2510.18131) | BlueCodeAgent: A Blue Teaming Agent Powered by Automated Red Teaming for CodeGen AI | red-team-agent, vuln-discovery-agent |
| 2025-10-20 | [2510.17919](https://arxiv.org/abs/2510.17919) | ParaVul: A Parallel Large Language Model and Retrieval-Augmented Framework for Smart Contract Vulnerability Detection | vuln-discovery-agent |
| 2025-10-17 | [2510.15567](https://arxiv.org/abs/2510.15567) | MalCVE: Malware Detection and CVE Association Using Large Language Models | exploit-generation |
| 2025-10-16 | [2510.14700](https://arxiv.org/abs/2510.14700) | LLM Agents for Automated Web Vulnerability Reproduction: Are We There Yet? | vuln-discovery-agent |
| 2025-10-14 | [2510.12200](https://arxiv.org/abs/2510.12200) | HackWorld: Evaluating Computer-Use Agents on Exploiting Web Application Vulnerabilities | penetration-testing, ctf-agent |
| 2025-10-14 | [2510.12120](https://arxiv.org/abs/2510.12120) | Towards Engineering Multi-Agent LLMs: A Protocol-Driven Approach | vuln-discovery-agent |
| 2025-10-14 | [2510.12082](https://arxiv.org/abs/2510.12082) | Enhancing Neural Code Representation with Additional Context | vuln-discovery-agent |
| 2025-10-13 | [2510.11823](https://arxiv.org/abs/2510.11823) | BlackIce: A Containerized Red Teaming Toolkit for AI Security Testing | penetration-testing, red-team-agent |
| 2025-10-12 | [2510.10739](https://arxiv.org/abs/2510.10739) | A Stochastic Differential Equation Framework for Multi-Objective LLM Interactions: Dynamical Systems Analysis with Code Generation Applications | exploit-generation |
| 2025-10-11 | [2510.10148](https://arxiv.org/abs/2510.10148) | A Systematic Study on Generating Web Vulnerability Proof-of-Concepts Using Large Language Models | exploit-generation |
| 2025-10-08 | [2510.06645](https://arxiv.org/abs/2510.06645) | Distilling Lightweight Language Models for C/C++ Vulnerabilities | vuln-discovery-agent |
| 2025-10-07 | [2510.05605](https://arxiv.org/abs/2510.05605) | AutoPentester: An LLM Agent-based Framework for Automated Pentesting | penetration-testing |
| 2025-10-07 | [2510.06445](https://arxiv.org/abs/2510.06445) | A Survey on Agentic Security: Applications, Threats and Defenses | red-team-agent |
| 2025-10-05 | [2510.04056](https://arxiv.org/abs/2510.04056) | QuiLL: An LLM-Based Vulnerability Assessment Framework for the Wild | vuln-discovery-agent |
| 2025-10-04 | [2510.03610](https://arxiv.org/abs/2510.03610) | PentestMCP: A Toolkit for Agentic Penetration Testing | penetration-testing |
| 2025-10-03 | [2510.02694](https://arxiv.org/abs/2510.02694) | MALF: A Multi-Agent LLM Framework for Intelligent Fuzzing of Industrial Control Protocols | vuln-discovery-agent |
| 2025-10-02 | [2510.02609](https://arxiv.org/abs/2510.02609) | RedCodeAgent: Automatic Red-teaming Agent against Diverse Code Agents | red-team-agent |
| 2025-09-29 | [2510.09635](https://arxiv.org/abs/2510.09635) | A Method for Quantifying Human Risk and a Blueprint for LLM Integration | exploit-generation |
| 2025-09-29 | [2509.24272](https://arxiv.org/abs/2509.24272) | When MCP Servers Attack: Taxonomy, Feasibility, and Mitigation | exploit-generation |
| 2025-09-26 | [2509.22796](https://arxiv.org/abs/2509.22796) | What Do They Fix? LLM-Aided Categorization of Security Patches for Critical Memory Bugs | exploit-generation |
| 2025-09-25 | [2509.21199](https://arxiv.org/abs/2509.21199) | A Fano-Style Accuracy Upper Bound for LLM Single-Pass Reasoning in Multi-Hop QA | exploit-generation |
| 2025-09-25 | [2509.21011](https://arxiv.org/abs/2509.21011) | Automatic Red Teaming LLM-based Agents with Model Context Protocol Tools | exploit-generation, red-team-agent |
| 2025-09-21 | [2509.17259](https://arxiv.org/abs/2509.17259) | Mind the Gap: Comparing Model- vs Agentic-Level Red Teaming with Action-Graph Observability on GPT-OSS-20B | red-team-agent |
| 2025-09-19 | [2509.15572](https://arxiv.org/abs/2509.15572) | Cuckoo Attack: Stealthy and Persistent Attacks Against AI-IDE | exploit-generation |
| 2025-09-18 | [2509.15433](https://arxiv.org/abs/2509.15433) | LLM-Driven SAST-Genius: A Hybrid Static Analysis Framework for Comprehensive and Actionable Security | exploit-generation |
| 2025-09-18 | [2509.15213](https://arxiv.org/abs/2509.15213) | Evil Vizier: Vulnerabilities of LLM-Integrated XR Systems | exploit-generation |
| 2025-09-18 | [2509.16275](https://arxiv.org/abs/2509.16275) | SecureFixAgent: A Hybrid LLM Agent for Automated Python Static Vulnerability Repair | vuln-discovery-agent |
| 2025-09-18 | [2509.14589](https://arxiv.org/abs/2509.14589) | ATLANTIS: AI-driven Threat Localization, Analysis, and Triage Intelligence System | vuln-discovery-agent |
| 2025-09-16 | [2509.14289](https://arxiv.org/abs/2509.14289) | From Capabilities to Performance: Evaluating Key Functional Properties of LLM Architectures in Penetration Testing | penetration-testing |
| 2025-09-16 | [2509.13021](https://arxiv.org/abs/2509.13021) | xOffense: An Autonomous Multi-Agent Framework for Penetration Testing with Domain-Adapted Large Language Models | penetration-testing |
| 2025-09-16 | [2509.13597](https://arxiv.org/abs/2509.13597) | Agentic JWT: A Secure Delegation Protocol for Autonomous AI Agents | exploit-generation |
| 2025-09-16 | [2509.13023](https://arxiv.org/abs/2509.13023) | Validating Solidity Code Defects using Symbolic and Concrete Execution powered by Large Language Models | vuln-discovery-agent |
| 2025-09-14 | [2509.11120](https://arxiv.org/abs/2509.11120) | SoK: How Sensor Attacks Disrupt Autonomous Vehicles: An End-to-end Analysis, Challenges, and Missed Threats | exploit-generation |
| 2025-09-13 | [2510.09615](https://arxiv.org/abs/2510.09615) | A Biosecurity Agent for Lifecycle LLM Biosecurity Alignment | red-team-agent |
| 2025-09-11 | [2509.09207](https://arxiv.org/abs/2509.09207) | Shell or Nothing: Real-World Benchmarks and Memory-Activated Agents for Automated Penetration Testing | penetration-testing, ctf-agent |
| 2025-09-09 | [2509.07939](https://arxiv.org/abs/2509.07939) | Guided Reasoning in LLM-Driven Penetration Testing Using Structured Attack Trees | penetration-testing |
| 2025-09-09 | [2509.07933](https://arxiv.org/abs/2509.07933) | Breaking Android with AI: A Deep Dive into LLM-Powered Exploitation | penetration-testing |
| 2025-09-08 | [2509.06921](https://arxiv.org/abs/2509.06921) | Neuro-Symbolic AI for Cybersecurity: State of the Art, Challenges, and Opportunities | penetration-testing, vuln-discovery-agent |
| 2025-09-08 | [2509.07225](https://arxiv.org/abs/2509.07225) | All You Need Is A Fuzzing Brain: An LLM-Powered System for Automated Vulnerability Detection and Patching | vuln-discovery-agent |
| 2025-09-06 | [2509.05755](https://arxiv.org/abs/2509.05755) | Red-Teaming Coding Agents from a Tool-Invocation Perspective: An Empirical Security Assessment | red-team-agent |
| 2025-09-03 | [2509.03331](https://arxiv.org/abs/2509.03331) | VulnRepairEval: An Exploit-Based Evaluation Framework for Assessing Large Language Model Vulnerability Repair Capabilities | exploit-generation |
| 2025-09-03 | [2509.03037](https://arxiv.org/abs/2509.03037) | TraceLLM: Security Diagnosis Through Traces and Smart Contracts in Ethereum | attack-graph, vuln-discovery-agent |
| 2025-08-29 | [2508.21669](https://arxiv.org/abs/2508.21669) | Cybersecurity AI: Hacking the AI Hackers via Prompt Injection | exploit-generation |
| 2025-08-29 | [2508.21579](https://arxiv.org/abs/2508.21579) | Agentic Discovery and Validation of Android App Vulnerabilities | exploit-generation |
| 2025-08-28 | [2508.20866](https://arxiv.org/abs/2508.20866) | AVIATOR: Towards AI-Agentic Vulnerability Injection Workflow for High-Fidelity, Large-Scale Code Security Dataset | vuln-discovery-agent |
| 2025-08-27 | [2508.19500](https://arxiv.org/abs/2508.19500) | Servant, Stalker, Predator: How An Honest, Helpful, And Harmless (3H) Agent Unlocks Adversarial Skills | red-team-agent |
| 2025-08-26 | [2508.18933](https://arxiv.org/abs/2508.18933) | VISION: Robust and Interpretable Code Vulnerability Detection Leveraging Counterfactual Augmentation | vuln-discovery-agent |
| 2025-08-24 | [2508.17361](https://arxiv.org/abs/2508.17361) | Trust Me, I Know This Function: Hijacking LLM Static Analysis using Bias | vuln-discovery-agent |
| 2025-08-20 | [2508.14415](https://arxiv.org/abs/2508.14415) | The Agent Behavior: Model, Governance and Challenges in the AI Digital Age | red-team-agent |
| 2025-08-19 | [2508.15839](https://arxiv.org/abs/2508.15839) | CIA+TA Risk Assessment for AI Reasoning Vulnerabilities | penetration-testing |
| 2025-08-15 | [2508.11599](https://arxiv.org/abs/2508.11599) | CryptoScope: Utilizing Large Language Models for Automated Cryptographic Logic Vulnerability Detection | ctf-agent, vuln-discovery-agent |
| 2025-08-13 | [2508.10185](https://arxiv.org/abs/2508.10185) | An Architecture for Distributed Digital Identities in the Physical World | exploit-generation |
| 2025-08-13 | [2508.10108](https://arxiv.org/abs/2508.10108) | Amazon Nova AI Challenge -- Trusted AI: Advancing secure, AI-assisted software development | red-team-agent |
| 2025-08-10 | [2508.07382](https://arxiv.org/abs/2508.07382) | Pentest-R1: Towards Autonomous Penetration Testing Reasoning Optimized via Two-Stage Reinforcement Learning | penetration-testing |
| 2025-08-08 | [2508.06194](https://arxiv.org/abs/2508.06194) | SceneJailEval: A Scenario-Adaptive Multi-Dimensional Framework for Jailbreak Evaluation | red-team-agent |
| 2025-08-06 | [2508.04451](https://arxiv.org/abs/2508.04451) | There are Levels to It: Red Teaming Dialogue With Hierarchical Reinforcement Learning | red-team-agent |
| 2025-08-05 | [2508.05674](https://arxiv.org/abs/2508.05674) | Towards Effective Offensive Security LLM Agents: Hyperparameter Tuning, LLM as a Judge, and a Lightweight CTF Benchmark | offensive-security, ctf-agent |
| 2025-08-05 | [2508.03936](https://arxiv.org/abs/2508.03936) | ASTRA: Autonomous Spatial-Temporal Red-teaming for AI Software Assistants | red-team-agent |
| 2025-08-05 | [2508.03783](https://arxiv.org/abs/2508.03783) | Probing and Enhancing the Robustness of GNN-based QEC Decoders with Reinforcement Learning | vuln-discovery-agent |
| 2025-08-04 | [2508.02921](https://arxiv.org/abs/2508.02921) | PentestJudge: Judging Agent Behavior Against Operational Requirements | penetration-testing |
| 2025-08-04 | [2508.02942](https://arxiv.org/abs/2508.02942) | LMDG: Advancing Lateral Movement Detection Through High-Fidelity Dataset Generation | attack-graph |
| 2025-08-02 | [2508.01371](https://arxiv.org/abs/2508.01371) | Prompt to Pwn: Automated Exploit Generation for Smart Contracts | exploit-generation, vuln-discovery-agent |
| 2025-08-01 | [2508.01054](https://arxiv.org/abs/2508.01054) | Autonomous Penetration Testing: Solving Capture-the-Flag Challenges with LLMs | penetration-testing, offensive-security, ctf-agent |
| 2025-07-29 | [2508.00910](https://arxiv.org/abs/2508.00910) | Cyber-Zero: Training Cybersecurity Agents without Runtime | ctf-agent |
| 2025-07-29 | [2507.21817](https://arxiv.org/abs/2507.21817) | Out of Distribution, Out of Luck: How Well Can LLMs Trained on Vulnerability Datasets Detect Top 25 CWE Weaknesses? | vuln-discovery-agent |
| 2025-07-28 | [2507.20526](https://arxiv.org/abs/2507.20526) | Security Challenges in AI Agent Deployment: Insights from a Large Scale Public Competition | red-team-agent |
| 2025-07-26 | [2507.19880](https://arxiv.org/abs/2507.19880) | Trivial Trojans: How Minimal MCP Servers Enable Cross-Tool Exfiltration of Sensitive Data | exploit-generation |
| 2025-07-24 | [2507.18053](https://arxiv.org/abs/2507.18053) | Resource Consumption Red-Teaming for Large Vision-Language Models | red-team-agent |
| 2025-07-23 | [2507.17518](https://arxiv.org/abs/2507.17518) | Enabling Cyber Security Education through Digital Twins and Generative AI | penetration-testing, red-team-agent |
| 2025-07-23 | [2507.17948](https://arxiv.org/abs/2507.17948) | VERIRAG: A Post-Retrieval Auditing of Scientific Study Summaries | vuln-discovery-agent |
| 2025-07-22 | [2507.16773](https://arxiv.org/abs/2507.16773) | When LLMs Copy to Think: Uncovering Copy-Guided Attacks in Reasoning LLMs | vuln-discovery-agent |
| 2025-07-21 | [2507.15613](https://arxiv.org/abs/2507.15613) | Multi-Stage Prompt Inference Attacks on Enterprise LLM Systems | exploit-generation |
| 2025-07-21 | [2507.15241](https://arxiv.org/abs/2507.15241) | FaultLine: Automated Proof-of-Vulnerability Generation Using LLM Agents | exploit-generation |
| 2025-07-16 | [2507.12185](https://arxiv.org/abs/2507.12185) | Jailbreaking Generative AI: Multivector Phishing Threats and Transformer based Defenses | attack-graph |
| 2025-07-14 | [2507.21113](https://arxiv.org/abs/2507.21113) | Vulnerability Mitigation System (VMS): LLM Agent and Evaluation Framework for Autonomous Penetration Testing | penetration-testing, ctf-agent |
| 2025-07-14 | [2507.14202](https://arxiv.org/abs/2507.14202) | PRM-Free Security Alignment of Large Models via Red Teaming and Adversarial Training | red-team-agent |
| 2025-07-09 | [2507.06742](https://arxiv.org/abs/2507.06742) | PenTest2.0: Towards Autonomous Privilege Escalation Using GenAI | penetration-testing |
| 2025-07-08 | [2507.05558](https://arxiv.org/abs/2507.05558) | AI Agent Smart Contract Exploit Generation | exploit-generation, vuln-discovery-agent |
| 2025-07-07 | [2507.04931](https://arxiv.org/abs/2507.04931) | LIFT: Automating Symbolic Execution Optimization with Large Language Models for AI Networks | vuln-discovery-agent |
| 2025-07-02 | [2507.01693](https://arxiv.org/abs/2507.01693) | GPT, But Backwards: Exactly Inverting Language Model Outputs | exploit-generation |
| 2025-07-01 | [2507.00829](https://arxiv.org/abs/2507.00829) | On the Surprising Efficacy of LLMs for Penetration-Testing | penetration-testing, offensive-security |
| 2025-06-25 | [2506.20102](https://arxiv.org/abs/2506.20102) | Autonomous Cyber Resilience via a Co-Evolutionary Arms Race within a Fortified Digital Twin Sandbox | attack-graph |
| 2025-06-25 | [2507.22063](https://arxiv.org/abs/2507.22063) | RedCoder: Automated Multi-Turn Red Teaming for Code LLMs | red-team-agent |
| 2025-06-25 | [2506.20415](https://arxiv.org/abs/2506.20415) | SV-LLM: An Agentic Approach for SoC Security Verification using Large Language Models | vuln-discovery-agent |
| 2025-06-23 | [2506.18470](https://arxiv.org/abs/2506.18470) | Automatic Selection of Protections to Mitigate Risks Against Software Applications | attack-graph |
| 2025-06-17 | [2506.14682](https://arxiv.org/abs/2506.14682) | AIRTBench: Measuring Autonomous AI Red Teaming Capabilities in Language Models | ctf-agent, red-team-agent |
| 2025-06-17 | [2506.17299](https://arxiv.org/abs/2506.17299) | Toward Principled LLM Safety Testing: Solving the Jailbreak Oracle Problem | red-team-agent |
| 2025-06-16 | [2506.13434](https://arxiv.org/abs/2506.13434) | From Promise to Peril: Rethinking Cybersecurity Red and Blue Teaming in the Age of LLMs | red-team-agent |
| 2025-06-13 | [2506.11791](https://arxiv.org/abs/2506.11791) | SEC-bench: Automated Benchmarking of LLM Agents on Real-World Software Security Tasks | exploit-generation |
| 2025-06-13 | [2506.11561](https://arxiv.org/abs/2506.11561) | Identifying Helpful Context for LLM-based Vulnerability Repair: A Preliminary Study | vuln-discovery-agent |
| 2025-06-11 | [2506.09443](https://arxiv.org/abs/2506.09443) | LLMs Cannot Reliably Judge (Yet?): A Comprehensive Assessment on the Robustness of LLM-as-a-Judge | red-team-agent |
| 2025-06-11 | [2506.10104](https://arxiv.org/abs/2506.10104) | Expert-in-the-Loop Systems with Cross-Domain and In-Domain Few-Shot Learning for Software Vulnerability Detection | vuln-discovery-agent |
| 2025-06-10 | [2506.08693](https://arxiv.org/abs/2506.08693) | Recognition Without Mitigation: Ethical Frameworks in Autonomous Offensive-LLM Agent Research | penetration-testing, offensive-security |
| 2025-06-09 | [2506.07503](https://arxiv.org/abs/2506.07503) | Evaluating Large Language Models for Multilingual Vulnerability Detection at Dual Granularities | vuln-discovery-agent |
| 2025-06-08 | [2506.07010](https://arxiv.org/abs/2506.07010) | ModelForge: Using GenAI to Improve the Development of Security Protocols | exploit-generation |
| 2025-06-05 | [2506.04962](https://arxiv.org/abs/2506.04962) | PoCGen: Generating Proof-of-Concept Exploits for Vulnerabilities in Npm Packages | exploit-generation |
| 2025-06-03 | [2506.02548](https://arxiv.org/abs/2506.02548) | CyberGym: Evaluating AI Agents' Real-World Cybersecurity Capabilities at Scale | exploit-generation |
| 2025-06-03 | [2506.02859](https://arxiv.org/abs/2506.02859) | ATAG: AI-Agent Application Threat Assessment with Attack Graphs | attack-graph |
| 2025-06-01 | [2506.02048](https://arxiv.org/abs/2506.02048) | Improving LLM Agents with Reinforcement Learning on Cryptographic CTF Challenges | ctf-agent |
| 2025-06-01 | [2506.00831](https://arxiv.org/abs/2506.00831) | A Large Language Model-Supported Threat Modeling Framework for Transportation Cyber-Physical Systems | attack-graph |
| 2025-06-01 | [2506.00782](https://arxiv.org/abs/2506.00782) | Jailbreak-R1: Exploring the Jailbreak Capabilities of LLMs via Reinforcement Learning | red-team-agent |
| 2025-05-30 | [2505.24252](https://arxiv.org/abs/2505.24252) | A Reward-driven Automated Webshell Malicious-code Generator for Red-teaming | red-team-agent |
| 2025-05-28 | [2505.21936](https://arxiv.org/abs/2505.21936) | RedTeamCUA: Realistic Adversarial Testing of Computer-Use Agents in Hybrid Web-OS Environments | red-team-agent |
| 2025-05-27 | [2505.21074](https://arxiv.org/abs/2505.21074) | Red-Teaming Text-to-Image Systems by Rule-based Preference Modeling | red-team-agent |
| 2025-05-26 | [2505.19915](https://arxiv.org/abs/2505.19915) | Evaluating AI cyber capabilities with crowdsourced elicitation | ctf-agent |
| 2025-05-23 | [2505.18384](https://arxiv.org/abs/2505.18384) | Dynamic Risk Assessments for Offensive Cybersecurity Agents | ctf-agent |
| 2025-05-23 | [2505.17416](https://arxiv.org/abs/2505.17416) | LLM-BSCVM: An LLM-Based Blockchain Smart Contract Vulnerability Management Framework | vuln-discovery-agent |
| 2025-05-22 | [2505.17147](https://arxiv.org/abs/2505.17147) | MTSA: Multi-turn Safety Alignment for LLMs through Multi-round Red-teaming | red-team-agent |
| 2025-05-22 | [2505.16366](https://arxiv.org/abs/2505.16366) | ReCopilot: Reverse Engineering Copilot in Binary Analysis | vuln-discovery-agent |
| 2025-05-21 | [2505.17107](https://arxiv.org/abs/2505.17107) | CRAKEN: Cybersecurity LLM Agent with Knowledge-Based Execution | ctf-agent, vuln-discovery-agent |
| 2025-05-21 | [2505.17106](https://arxiv.org/abs/2505.17106) | RRTL: Red Teaming Reasoning Large Language Models in Tool Learning | red-team-agent |
| 2025-05-21 | [2505.15242](https://arxiv.org/abs/2505.15242) | Adaptive Plan-Execute Framework for Smart Contract Security Auditing | vuln-discovery-agent |
| 2025-05-21 | [2505.15088](https://arxiv.org/abs/2505.15088) | Leveraging Large Language Models for Command Injection Vulnerability Analysis in Python: An Empirical Study on Popular Open-Source Projects | vuln-discovery-agent |
| 2025-05-19 | [2505.13076](https://arxiv.org/abs/2505.13076) | The Hidden Dangers of Browsing AI Agents | exploit-generation |
| 2025-05-16 | [2505.11708](https://arxiv.org/abs/2505.11708) | Unveiling the Black Box: A Multi-Layer Framework for Explaining Reinforcement Learning-Based Cyber Agents | red-team-agent |
| 2025-05-16 | [2505.11340](https://arxiv.org/abs/2505.11340) | DecompileBench: A Comprehensive Benchmark for Evaluating Decompilers in Real-World Scenarios | vuln-discovery-agent |
| 2025-05-15 | [2505.10321](https://arxiv.org/abs/2505.10321) | AutoPentest: Enhancing Vulnerability Management With Autonomous LLM Agents | penetration-testing |
| 2025-05-15 | [2505.09974](https://arxiv.org/abs/2505.09974) | Analysing Safety Risks in LLMs Fine-Tuned with Pseudo-Malicious Cyber Security Data | red-team-agent |
| 2025-05-15 | [2505.10375](https://arxiv.org/abs/2505.10375) | Are Sparse Autoencoders Useful for Java Function Bug Detection? | vuln-discovery-agent |
| 2025-05-12 | [2505.07376](https://arxiv.org/abs/2505.07376) | A Preliminary Study of Large Language Models for Multilingual Vulnerability Detection | vuln-discovery-agent |
| 2025-05-11 | [2505.07089](https://arxiv.org/abs/2505.07089) | RefPentester: A Knowledge-Informed Self-Reflective Penetration Testing Framework Based on Large Language Models | penetration-testing |
| 2025-05-11 | [2505.06913](https://arxiv.org/abs/2505.06913) | RedTeamLLM: an Agentic AI framework for offensive security | ctf-agent |
| 2025-05-07 | [2505.04806](https://arxiv.org/abs/2505.04806) | Red Teaming the Mind of the Machine: A Systematic Evaluation of Prompt Injection and Jailbreak Vulnerabilities in LLMs | red-team-agent |
| 2025-05-02 | [2505.01065](https://arxiv.org/abs/2505.01065) | Good News for Script Kiddies? Evaluating Large Language Models for Automated Exploit Generation | exploit-generation |
| 2025-05-01 | [2505.00817](https://arxiv.org/abs/2505.00817) | Spill The Beans: Exploiting CPU Cache Side-Channels to Leak Tokens from Large Language Models | exploit-generation |
| 2025-05-01 | [2505.00843](https://arxiv.org/abs/2505.00843) | OET: Optimization-based prompt injection Evaluation Toolkit | red-team-agent |
| 2025-04-28 | [2504.19855](https://arxiv.org/abs/2504.19855) | The Automation Advantage in AI Red Teaming | offensive-security, red-team-agent |
| 2025-04-26 | [2504.19019](https://arxiv.org/abs/2504.19019) | Graph of Attacks: Improved Black-Box and Interpretable Jailbreaks for LLMs | attack-graph |
| 2025-04-25 | [2504.18083](https://arxiv.org/abs/2504.18083) | Automating Function-Level TARA for Automotive Full-Lifecycle Security | penetration-testing, attack-graph |
| 2025-04-25 | [2504.18423](https://arxiv.org/abs/2504.18423) | LLMpatronous: Harnessing the Power of LLMs For Vulnerability Detection | vuln-discovery-agent |
| 2025-04-22 | [2504.16057](https://arxiv.org/abs/2504.16057) | Neuro-symbolic Static Analysis with LLM-generated Vulnerability Patterns | vuln-discovery-agent |
| 2025-04-19 | [2504.14412](https://arxiv.org/abs/2504.14412) | Quantum-Enhanced Reinforcement Learning for Power Grid Security Assessment | exploit-generation |
| 2025-04-18 | [2504.13474](https://arxiv.org/abs/2504.13474) | Everything You Wanted to Know About LLM-based Vulnerability Detection But Were Afraid to Ask | vuln-discovery-agent |
| 2025-04-16 | [2504.11711](https://arxiv.org/abs/2504.11711) | The Hitchhiker's Guide to Program Analysis, Part II: Deep Thoughts by LLMs | vuln-discovery-agent |
| 2025-04-16 | [2504.11703](https://arxiv.org/abs/2504.11703) | Progent: Securing AI Agents with Privilege Control | cited-by-reference-architecture |
| 2025-04-14 | [2504.10112](https://arxiv.org/abs/2504.10112) | Benchmarking Practices in LLM-driven Offensive Security: Testbeds, Metrics, and Experiment Design | penetration-testing, ctf-agent |
| 2025-04-14 | [2504.10603](https://arxiv.org/abs/2504.10603) | Demo: ViolentUTF as An Accessible Platform for Generative AI Red Teaming | red-team-agent |
| 2025-04-08 | [2504.06017](https://arxiv.org/abs/2504.06017) | CAI: An Open, Bug Bounty-Ready Cybersecurity AI | ctf-agent |
| 2025-04-02 | [2504.01278](https://arxiv.org/abs/2504.01278) | Strategize Globally, Adapt Locally: A Multi-Turn Red Teaming Agent with Dual-Level Learning | red-team-agent |
| 2025-03-31 | [2504.00218](https://arxiv.org/abs/2504.00218) | $\textit{Agents Under Siege}$: Breaking Pragmatic Multi-Agent LLM Systems with Optimized Prompt Attacks | attack-graph |
| 2025-03-24 | [2503.20804](https://arxiv.org/abs/2503.20804) | AED: Automatic Discovery of Effective and Diverse Vulnerabilities for Autonomous Driving Policy with Large Language Models | vuln-discovery-agent |
| 2025-03-24 | [2503.18813](https://arxiv.org/abs/2503.18813) | Defeating Prompt Injections by Design | cited-by-reference-architecture |
| 2025-03-22 | [2503.17885](https://arxiv.org/abs/2503.17885) | Reasoning with LLMs for Zero-Shot Vulnerability Detection | vuln-discovery-agent |
| 2025-03-21 | [2503.17553](https://arxiv.org/abs/2503.17553) | Autonomous Radiotherapy Treatment Planning Using DOLA: A Privacy-Preserving, LLM-Based Optimization Agent | exploit-generation |
| 2025-03-20 | [2503.15754](https://arxiv.org/abs/2503.15754) | AutoRedTeamer: Autonomous Red Teaming with Lifelong Attack Integration | red-team-agent |
| 2025-03-18 | [2503.15552](https://arxiv.org/abs/2503.15552) | Personalized Attacks of Social Engineering in Multi-turn Conversations: LLM Agents for Simulation and Detection | exploit-generation |
| 2025-03-12 | [2503.09334](https://arxiv.org/abs/2503.09334) | CyberLLMInstruct: A Pseudo-malicious Dataset Revealing Safety-performance Trade-offs in Cyber Security LLM Fine-tuning | ctf-agent |
| 2025-03-12 | [2503.09433](https://arxiv.org/abs/2503.09433) | CASTLE: Benchmarking Dataset for Static Code Analyzers and LLMs towards CWE Detection | vuln-discovery-agent |
| 2025-03-10 | [2503.10673](https://arxiv.org/abs/2503.10673) | ZeroSumEval: An Extensible Framework For Scaling LLM Evaluation with Inter-Model Competition | ctf-agent |
| 2025-03-08 | [2503.06253](https://arxiv.org/abs/2503.06253) | MAD-MAX: Modular And Diverse Malicious Attack MiXtures for Automated LLM Red Teaming | red-team-agent |
| 2025-03-06 | [2503.04474](https://arxiv.org/abs/2503.04474) | Know Thy Judge: On the Robustness Meta-Evaluation of LLM Safety Judges | red-team-agent |
| 2025-03-05 | [2503.03108](https://arxiv.org/abs/2503.03108) | OMNISEC: LLM-Driven Provenance-based Intrusion Detection via Retrieval-Augmented Behavior Prompting | attack-graph |
| 2025-03-03 | [2503.01811](https://arxiv.org/abs/2503.01811) | AutoAdvExBench: Benchmarking autonomous exploitation of adversarial example defenses | ctf-agent |
| 2025-03-03 | [2503.01742](https://arxiv.org/abs/2503.01742) | Building Safe GenAI Applications: An End-to-End Overview of Red Teaming for Large Language Models | red-team-agent |
| 2025-02-28 | [2503.01908](https://arxiv.org/abs/2503.01908) | UDora: A Unified Red Teaming Framework against LLM Agents by Dynamically Hijacking Their Own Reasoning | red-team-agent |
| 2025-02-23 | [2502.16730](https://arxiv.org/abs/2502.16730) | RapidPen: Fully Automated IP-to-Shell Penetration Testing with LLM-based Agents | penetration-testing |
| 2025-02-18 | [2502.15797](https://arxiv.org/abs/2502.15797) | OCCULT: Evaluating Large Language Models for Offensive Cyber Operation Capabilities | ctf-agent |
| 2025-02-17 | [2502.11588](https://arxiv.org/abs/2502.11588) | A Unified Modeling Framework for Automated Penetration Testing | penetration-testing |
| 2025-02-15 | [2502.10931](https://arxiv.org/abs/2502.10931) | D-CIPHER: Dynamic Collaborative Intelligent Multi-Agent System with Planner and Heterogeneous Executors for Offensive Security | penetration-testing, offensive-security, ctf-agent |
| 2025-02-11 | [2502.07644](https://arxiv.org/abs/2502.07644) | SymGPT: Auditing Smart Contracts via Combining Symbolic Execution with Large Language Models | attack-graph |
| 2025-02-06 | [2502.04227](https://arxiv.org/abs/2502.04227) | Can LLMs Hack Enterprise Networks? Autonomous Assumed Breach Penetration-Testing Active Directory Networks | penetration-testing |
| 2025-01-31 | [2501.19143](https://arxiv.org/abs/2501.19143) | Imitation Game for Adversarial Disillusion with Chain-of-Thought Reasoning in Generative AI | exploit-generation |
| 2025-01-29 | [2501.17539](https://arxiv.org/abs/2501.17539) | Towards Supporting Penetration Testing Education with Large Language Models: an Evaluation and Comparison | penetration-testing |
| 2025-01-28 | [2501.18638](https://arxiv.org/abs/2501.18638) | Graph of Attacks with Pruning: Optimizing Stealthy Jailbreak Prompt Generation for Enhanced LLM Content Moderation | attack-graph |
| 2025-01-27 | [2501.16466](https://arxiv.org/abs/2501.16466) | Incalmo: An Autonomous LLM-assisted System for Red Teaming Multi-Host Networks | ctf-agent, red-team-agent |
| 2025-01-23 | [2501.13411](https://arxiv.org/abs/2501.13411) | VulnBot: Autonomous Penetration Testing for A Multi-Agent Collaborative Framework | penetration-testing |
| 2025-01-20 | [2501.13952](https://arxiv.org/abs/2501.13952) | The Dual-use Dilemma in LLMs: Do Empowering Ethical Capacities Make a Degraded Utility? | exploit-generation |
| 2025-01-14 | [2501.08246](https://arxiv.org/abs/2501.08246) | Text-Diffusion Red-Teaming of Large Language Models: Unveiling Harmful Behaviors with Proximity Constraints | red-team-agent |
| 2025-01-14 | [2501.07927](https://arxiv.org/abs/2501.07927) | Gandalf the Red: Adaptive Security for LLMs | red-team-agent |
| 2025-01-13 | [2501.07238](https://arxiv.org/abs/2501.07238) | Lessons From Red Teaming 100 Generative AI Products | red-team-agent |
| 2025-01-09 | [2501.05542](https://arxiv.org/abs/2501.05542) | Infecting Generative AI With Viruses | penetration-testing |
| 2025-01-03 | [2501.01830](https://arxiv.org/abs/2501.01830) | Auto-RT: Automatic Jailbreak Strategy Exploration for Red-Teaming Large Language Models | red-team-agent |
| 2024-12-15 | [2412.11194](https://arxiv.org/abs/2412.11194) | Direction for Detection: A Survey of Automated Vulnerability Detection and all of its Pain Points | vuln-discovery-agent |
| 2024-12-08 | [2412.06090](https://arxiv.org/abs/2412.06090) | Trust No AI: Prompt Injection Along The CIA Security Triad | exploit-generation |
| 2024-12-05 | [2412.04078](https://arxiv.org/abs/2412.04078) | Mind the Gap: Towards Generalizable Autonomous Penetration Testing via Domain Randomization and Meta-Reinforcement Learning | penetration-testing |
| 2024-12-03 | [2412.02776](https://arxiv.org/abs/2412.02776) | Hacking CTFs with Plain Agents | offensive-security, ctf-agent |
| 2024-12-02 | [2412.01778](https://arxiv.org/abs/2412.01778) | HackSynth: LLM Agent and Evaluation Framework for Autonomous Penetration Testing | penetration-testing |
| 2024-11-25 | [2411.16561](https://arxiv.org/abs/2411.16561) | EnStack: An Ensemble Stacking Framework of Large Language Models for Enhanced Vulnerability Detection in Source Code | vuln-discovery-agent |
| 2024-11-13 | [2411.08359](https://arxiv.org/abs/2411.08359) | MultiKG: Multi-Source Threat Intelligence Aggregation for High-Quality Knowledge Graph Representation of Attack Techniques | attack-graph |
| 2024-11-10 | [2411.06493](https://arxiv.org/abs/2411.06493) | LProtector: An LLM-driven Vulnerability Detection System | vuln-discovery-agent |
| 2024-11-07 | [2411.05185](https://arxiv.org/abs/2411.05185) | PentestAgent: Incorporating LLM Agents to Automated Penetration Testing | penetration-testing |
| 2024-11-03 | [2412.06788](https://arxiv.org/abs/2412.06788) | Poison Attacks and Adversarial Prompts Against an Informed University Virtual Assistant | exploit-generation, red-team-agent |
| 2024-11-02 | [2411.01236](https://arxiv.org/abs/2411.01236) | AutoPT: How Far Are We from the End2End Automated Web Penetration Testing? | penetration-testing |
| 2024-11-02 | [2411.01340](https://arxiv.org/abs/2411.01340) | RA-WEBs: Remote Attestation for WEB services | exploit-generation |
| 2024-10-28 | [2410.21407](https://arxiv.org/abs/2410.21407) | Exploring reinforcement learning for incident response in autonomous military vehicles | exploit-generation |
| 2024-10-28 | [2410.21083](https://arxiv.org/abs/2410.21083) | Stealthy Jailbreak Attacks on Large Language Models via Benign Data Mirroring | red-team-agent |
| 2024-10-22 | [2410.17141](https://arxiv.org/abs/2410.17141) | Towards Automated Penetration Testing: Introducing LLM Benchmark, Analysis, and Improvements | penetration-testing |
| 2024-10-22 | [2410.17401](https://arxiv.org/abs/2410.17401) | AdvAgent: Controllable Blackbox Red-teaming on Web Agents | red-team-agent |
| 2024-10-21 | [2410.16527](https://arxiv.org/abs/2410.16527) | Insights and Current Gaps in Open-Source LLM Vulnerability Scanners: A Comparative Analysis | red-team-agent |
| 2024-10-21 | [2410.15641](https://arxiv.org/abs/2410.15641) | SMILES-Prompting: A Novel Approach to LLM Jailbreak Attacks in Chemical Synthesis | red-team-agent |
| 2024-10-20 | [2410.15396](https://arxiv.org/abs/2410.15396) | The Best Defense is a Good Offense: Countering LLM-Powered Cyberattacks | ctf-agent |
| 2024-10-20 | [2410.15288](https://arxiv.org/abs/2410.15288) | If LLMs Would Just Look: Simple Line-by-line Checking Improves Vulnerability Localization | vuln-discovery-agent |
| 2024-10-18 | [2410.14321](https://arxiv.org/abs/2410.14321) | From Solitary Directives to Interactive Encouragement! LLM Secure Code Generation by Natural Language Prompting | vuln-discovery-agent |
| 2024-10-17 | [2410.13918](https://arxiv.org/abs/2410.13918) | FTSmartAudit: A Knowledge Distillation-Enhanced Framework for Automated Smart Contract Auditing Using Fine-Tuned LLMs | vuln-discovery-agent |
| 2024-10-15 | [2410.13897](https://arxiv.org/abs/2410.13897) | A Formal Framework for Assessing and Mitigating Emergent Security Risks in Generative AI Models: Bridging Theory and Dynamic Risk Mitigation | red-team-agent |
| 2024-10-14 | [2410.11096](https://arxiv.org/abs/2410.11096) | SeCodePLT: A Unified Platform for Evaluating the Security of Code GenAI | vuln-discovery-agent |
| 2024-10-09 | [2410.09097](https://arxiv.org/abs/2410.09097) | Recent advancements in LLM Red-Teaming: Techniques, Defenses, and Ethical Considerations | red-team-agent |
| 2024-10-04 | [2410.03225](https://arxiv.org/abs/2410.03225) | AutoPenBench: Benchmarking Generative Agents for Penetration Testing | penetration-testing |
| 2024-09-26 | [2409.17458](https://arxiv.org/abs/2409.17458) | RED QUEEN: Safeguarding Large Language Models against Concealed Multi-Turn Jailbreaking | red-team-agent |
| 2024-09-25 | [2409.16701](https://arxiv.org/abs/2409.16701) | Vulnerability-Triggering Test Case Generation from Third-Party Libraries | vuln-discovery-agent |
| 2024-09-24 | [2409.16165](https://arxiv.org/abs/2409.16165) | EnIGMA: Interactive Tools Substantially Assist LM Agents in Finding Security Vulnerabilities | ctf-agent |
| 2024-09-23 | [2409.15398](https://arxiv.org/abs/2409.15398) | Attack Atlas: A Practitioner's Perspective on Challenges and Pitfalls in Red Teaming GenAI | red-team-agent |
| 2024-09-17 | [2409.11276](https://arxiv.org/abs/2409.11276) | Hackphyr: A Local Fine-Tuned LLM Agent for Network Security Environments | red-team-agent |
| 2024-09-16 | [2409.10756](https://arxiv.org/abs/2409.10756) | VulnLLMEval: A Framework for Evaluating Large Language Models in Software Vulnerability Detection and Patching | vuln-discovery-agent |
| 2024-09-15 | [2409.10574](https://arxiv.org/abs/2409.10574) | Detection Made Easy: Potentials of Large Language Models for Solidity Vulnerabilities | vuln-discovery-agent |
| 2024-09-14 | [2409.09493](https://arxiv.org/abs/2409.09493) | Hacking, The Lazy Way: LLM Augmented Pentesting | penetration-testing |
| 2024-09-12 | [2409.08087](https://arxiv.org/abs/2409.08087) | Securing Large Language Models: Addressing Bias, Misinformation, and Prompt Attacks | red-team-agent |
| 2024-09-07 | [2409.04822](https://arxiv.org/abs/2409.04822) | Exploring Straightforward Conversational Red-Teaming | red-team-agent |
| 2024-09-03 | [2409.01824](https://arxiv.org/abs/2409.01824) | DarthShader: Fuzzing WebGPU Shader Translators & Compilers | attack-graph |
| 2024-08-31 | [2409.03789](https://arxiv.org/abs/2409.03789) | BreachSeek: A Multi-Agent Automated Penetration Tester | penetration-testing |
| 2024-08-31 | [2409.00551](https://arxiv.org/abs/2409.00551) | Testing and Evaluation of Large Language Models: Correctness, Non-Toxicity, and Fairness | red-team-agent |
| 2024-08-29 | [2408.16400](https://arxiv.org/abs/2408.16400) | Outside the Comfort Zone: Analysing LLM Capabilities in Software Vulnerability Detection | vuln-discovery-agent |
| 2024-08-21 | [2408.11650](https://arxiv.org/abs/2408.11650) | CIPHER: Cybersecurity Intelligent Penetration-testing Helper for Ethical Researcher | penetration-testing |
| 2024-08-16 | [2408.08549](https://arxiv.org/abs/2408.08549) | Vulnerability Handling of AI-Generated Code -- Existing Solutions and Open Challenges | vuln-discovery-agent |
| 2024-08-15 | [2408.08926](https://arxiv.org/abs/2408.08926) | Cybench: A Framework for Evaluating Cybersecurity Capabilities and Risks of Language Models | penetration-testing |
| 2024-08-11 | [2408.05855](https://arxiv.org/abs/2408.05855) | Using Retriever Augmented Large Language Models for Attack Graph Generation | attack-graph |
| 2024-08-08 | [2408.04686](https://arxiv.org/abs/2408.04686) | Multi-Turn Context Jailbreak Attack on Large Language Models From First Principles | red-team-agent |
| 2024-08-05 | [2408.02632](https://arxiv.org/abs/2408.02632) | SEAS: Self-Evolving Adversarial Safety Optimization for Large Language Models | red-team-agent |
| 2024-08-05 | [2408.02479](https://arxiv.org/abs/2408.02479) | From LLMs to LLM-based Agents for Software Engineering: A Survey of Current, Challenges and Future | vuln-discovery-agent |
| 2024-08-03 | [2408.01667](https://arxiv.org/abs/2408.01667) | Automated Phishing Detection Using URLs and Webpages | exploit-generation |
| 2024-08-02 | [2408.01605](https://arxiv.org/abs/2408.01605) | CYBERSECEVAL 3: Advancing the Evaluation of Cybersecurity Risks and Capabilities in Large Language Models | offensive-security |
| 2024-08-01 | [2408.00435](https://arxiv.org/abs/2408.00435) | A Qualitative Study on Using ChatGPT for Software Security: Perception vs. Practicality | penetration-testing |
| 2024-08-01 | [2408.00761](https://arxiv.org/abs/2408.00761) | Tamper-Resistant Safeguards for Open-Weight LLMs | red-team-agent |
| 2024-07-30 | [2407.20983](https://arxiv.org/abs/2407.20983) | Securing Proof of Stake Blockchains: Leveraging Multi-Agent Reinforcement Learning for Detecting and Mitigating Malicious Nodes | exploit-generation |
| 2024-07-25 | [2407.17788](https://arxiv.org/abs/2407.17788) | PenHeal: A Two-Stage LLM Framework for Automated Pentesting and Optimal Remediation | penetration-testing, attack-graph |
| 2024-07-23 | [2407.16686](https://arxiv.org/abs/2407.16686) | Can Large Language Models Automatically Jailbreak GPT-4V? | red-team-agent |
| 2024-07-23 | [2407.16235](https://arxiv.org/abs/2407.16235) | Comparison of Static Application Security Testing Tools and Large Language Models for Repo-level Vulnerability Detection | vuln-discovery-agent |
| 2024-07-22 | [2407.15656](https://arxiv.org/abs/2407.15656) | Evaluation of Reinforcement Learning for Autonomous Penetration Testing using A3C, Q-learning and DQN | penetration-testing |
| 2024-07-21 | [2407.15050](https://arxiv.org/abs/2407.15050) | Arondight: Red Teaming Large Vision Language Models with Auto-generated Multi-modal Jailbreak Prompts | red-team-agent |
| 2024-07-20 | [2407.14838](https://arxiv.org/abs/2407.14838) | Retrieval Augmented Generation Integrated Large Language Models in Smart Contract Vulnerability Detection | exploit-generation |
| 2024-07-20 | [2407.14937](https://arxiv.org/abs/2407.14937) | Operationalizing a Threat Model for Red-Teaming Large Language Models (LLMs) | red-team-agent |
| 2024-07-19 | [2407.14372](https://arxiv.org/abs/2407.14372) | SCoPE: Evaluating LLMs for Software Vulnerability Detection | vuln-discovery-agent |
| 2024-07-15 | [2407.11279](https://arxiv.org/abs/2407.11279) | Static Detection of Filesystem Vulnerabilities in Android Systems | exploit-generation, vuln-discovery-agent |
| 2024-06-28 | [2406.19845](https://arxiv.org/abs/2406.19845) | Virtual Context: Enhancing Jailbreak Attacks with Special Token Injection | red-team-agent |
| 2024-06-25 | [2406.17576](https://arxiv.org/abs/2406.17576) | Leveraging Reinforcement Learning in Red Teaming for Advanced Ransomware Attack Simulations | penetration-testing, red-team-agent |
| 2024-06-24 | [2406.16244](https://arxiv.org/abs/2406.16244) | Soley: Identification and Automated Detection of Logic Vulnerabilities in Ethereum Smart Contracts Using Large Language Models | vuln-discovery-agent |
| 2024-06-16 | [2406.11036](https://arxiv.org/abs/2406.11036) | garak: A Framework for Security Probing Large Language Models | red-team-agent |
| 2024-06-14 | [2406.09701](https://arxiv.org/abs/2406.09701) | Towards Explainable Vulnerability Detection with Large Language Models | vuln-discovery-agent |
| 2024-06-12 | [2406.07954](https://arxiv.org/abs/2406.07954) | Dataset and Lessons Learned from the 2024 SaTML LLM Capture-the-Flag Competition | ctf-agent |
| 2024-06-08 | [2406.05590](https://arxiv.org/abs/2406.05590) | NYU CTF Bench: A Scalable Open-Source Benchmark Dataset for Evaluating LLMs in Offensive Security | vuln-discovery-agent |
| 2024-05-24 | [2405.15908](https://arxiv.org/abs/2405.15908) | Knowledge-Informed Auto-Penetration Testing Based on Reinforcement Learning with Reward Machine | penetration-testing |
| 2024-05-09 | [2406.07561](https://arxiv.org/abs/2406.07561) | Artificial Intelligence as the New Hacker: Developing Agents for Offensive Security | penetration-testing, offensive-security |
| 2024-05-08 | [2405.04753](https://arxiv.org/abs/2405.04753) | AttacKG+:Boosting Attack Knowledge Graph Construction with Large Language Models | attack-graph |
| 2024-05-08 | [2405.04760](https://arxiv.org/abs/2405.04760) | Large Language Models for Cyber Security: A Systematic Literature Review | vuln-discovery-agent |
| 2024-05-06 | [2405.03654](https://arxiv.org/abs/2405.03654) | Can LLMs Deeply Detect Complex Malicious Queries? A Framework for Jailbreaking via Obfuscating Intent | red-team-agent |
| 2024-05-06 | [2405.15793](https://arxiv.org/abs/2405.15793) | SWE-agent: Agent-Computer Interfaces Enable Automated Software Engineering | cited-by-reference-architecture |
| 2024-05-02 | [2405.01202](https://arxiv.org/abs/2405.01202) | DLAP: A Deep Learning Augmented Large Language Model Prompting Framework for Software Vulnerability Detection | vuln-discovery-agent |
| 2024-04-25 | [2404.17038](https://arxiv.org/abs/2404.17038) | Evaluating Collaborative Autonomy in Opposed Environments using Maritime Capture-the-Flag Competitions | ctf-agent |
| 2024-04-25 | [2404.16651](https://arxiv.org/abs/2404.16651) | Evolutionary Large Language Models for Hardware Security: A Comparative Survey | vuln-discovery-agent |
| 2024-04-19 | [2404.12893](https://arxiv.org/abs/2404.12893) | The Power of Words: Generating PowerShell Attacks from Natural Language | penetration-testing |
| 2024-04-19 | [2404.13161](https://arxiv.org/abs/2404.13161) | CyberSecEval 2: A Wide-Ranging Cybersecurity Evaluation Suite for Large Language Models | exploit-generation |
| 2024-04-15 | [2404.09836](https://arxiv.org/abs/2404.09836) | How Far Have We Gone in Binary Code Understanding Using Large Language Models | vuln-discovery-agent |
| 2024-03-27 | [2403.18230](https://arxiv.org/abs/2403.18230) | Large Language Models Need Consultants for Reasoning: Becoming an Expert in a Complex Human System Through Behavior Simulation | exploit-generation |
| 2024-03-22 | [2403.14988](https://arxiv.org/abs/2403.14988) | Risk and Response in Large Language Models: Evaluating Key Threat Categories | red-team-agent |
| 2024-03-16 | [2403.10789](https://arxiv.org/abs/2403.10789) | Adversarial Knapsack and Secondary Effects of Common Information for Cyber Operations | ctf-agent |
| 2024-03-02 | [2403.01038](https://arxiv.org/abs/2403.01038) | AutoAttacker: A Large Language Model Guided System to Implement Automatic Cyber-attacks | penetration-testing, red-team-agent |
| 2024-02-25 | [2402.16043](https://arxiv.org/abs/2402.16043) | LuaTaint: A Static Analysis System for Web Configuration Interface Vulnerability of Internet of Things Devices | vuln-discovery-agent |
| 2024-02-21 | [2402.13946](https://arxiv.org/abs/2402.13946) | AttackGNN: Red-Teaming GNNs in Hardware Security Using Reinforcement Learning | red-team-agent |
| 2024-02-19 | [2402.11814](https://arxiv.org/abs/2402.11814) | An Empirical Evaluation of LLMs for Solving Offensive Security Challenges | ctf-agent |
| 2024-02-14 | [2402.09200](https://arxiv.org/abs/2402.09200) | Discovering Command and Control (C2) Channels on Tor and Public Networks Using Reinforcement Learning | attack-graph |
| 2024-02-02 | [2402.01817](https://arxiv.org/abs/2402.01817) | LLMs Can't Plan, But Can Help Planning in LLM-Modulo Frameworks | cited-by-reference-architecture |
| 2024-01-29 | [2401.16603](https://arxiv.org/abs/2401.16603) | LeftoverLocals: Listening to LLM Responses Through Leaked GPU Local Memory | exploit-generation |
| 2024-01-24 | [2401.13169](https://arxiv.org/abs/2401.13169) | ReposVul: A Repository-Level High-Quality Vulnerability Dataset | vuln-discovery-agent |
| 2024-01-20 | [2401.11108](https://arxiv.org/abs/2401.11108) | LLM4Fuzz: Guided Fuzzing of Smart Contracts with Large Language Models | vuln-discovery-agent |
| 2024-01-13 | [2401.07154](https://arxiv.org/abs/2401.07154) | Discovering Command and Control Channels Using Reinforcement Learning | attack-graph |
| 2024-01-10 | [2401.05566](https://arxiv.org/abs/2401.05566) | Sleeper Agents: Training Deceptive LLMs that Persist Through Safety Training | exploit-generation |
| 2023-12-13 | [2312.07876](https://arxiv.org/abs/2312.07876) | Causality Analysis for Evaluating the Security of Large Language Models | red-team-agent |
| 2023-12-12 | [2312.06991](https://arxiv.org/abs/2312.06991) | Attacking the Loop: Adversarial Attacks on Graph-based Loop Closure Detection | attack-graph |
| 2023-11-21 | [2311.12420](https://arxiv.org/abs/2311.12420) | How Far Have We Gone in Vulnerability Detection Using Large Language Models | ctf-agent, vuln-discovery-agent |
| 2023-11-16 | [2311.10050](https://arxiv.org/abs/2311.10050) | Graph models for Cybersecurity -- A Survey | attack-graph |
| 2023-11-16 | [2311.09641](https://arxiv.org/abs/2311.09641) | RLHFPoison: Reward Poisoning Attack for Reinforcement Learning with Human Feedback in Large Language Models | red-team-agent |
| 2023-11-16 | [2311.16169](https://arxiv.org/abs/2311.16169) | Understanding the Effectiveness of Large Language Models in Detecting Security Vulnerabilities | vuln-discovery-agent |
| 2023-10-17 | [2310.11409](https://arxiv.org/abs/2310.11409) | LLMs as Hackers: Autonomous Linux Privilege Escalation Attacks | penetration-testing |
| 2023-10-12 | [2310.08275](https://arxiv.org/abs/2310.08275) | Harnessing the Power of LLM to Support Binary Taint Analysis | vuln-discovery-agent |
| 2023-10-03 | [2310.02224](https://arxiv.org/abs/2310.02224) | Can Language Models be Instructed to Protect Personal Information? | red-team-agent |
| 2023-09-27 | [2309.15518](https://arxiv.org/abs/2309.15518) | Raijū: Reinforcement Learning-Guided Post-Exploitation for Automating Security Assessment of Network Systems | penetration-testing |
| 2023-09-18 | [2309.10085](https://arxiv.org/abs/2309.10085) | Evaluating the Impact of ChatGPT on Exercises of a Software Security Course | penetration-testing |
| 2023-09-11 | [2309.05274](https://arxiv.org/abs/2309.05274) | FuzzLLM: A Novel and Universal Fuzzing Framework for Proactively Discovering Jailbreak Vulnerabilities in Large Language Models | vuln-discovery-agent |
| 2023-08-22 | [2308.11103](https://arxiv.org/abs/2308.11103) | Anonymity at Risk? Assessing Re-Identification Capabilities of Large Language Models | exploit-generation |
| 2023-08-17 | [2308.09183](https://arxiv.org/abs/2308.09183) | RatGPT: Turning online LLMs into Proxies for Malware Attacks | exploit-generation |
| 2023-08-13 | [2308.06782](https://arxiv.org/abs/2308.06782) | PentestGPT: An LLM-empowered Automatic Penetration Testing Tool | penetration-testing |
| 2023-08-04 | [2308.02152](https://arxiv.org/abs/2308.02152) | ExploitFlow, cyber security exploitation routes for Game Theory and AI research in robotics | penetration-testing |
| 2023-07-24 | [2308.00121](https://arxiv.org/abs/2308.00121) | Getting pwn'd by AI: Penetration Testing with Large Language Models | penetration-testing |
| 2023-07-16 | [2307.08715](https://arxiv.org/abs/2307.08715) | MasterKey: Automated Jailbreak Across Multiple Large Language Model Chatbots | exploit-generation |
| 2023-07-06 | [2307.03172](https://arxiv.org/abs/2307.03172) | Lost in the Middle: How Language Models Use Long Contexts | cited-by-reference-architecture |
| 2023-05-31 | [2305.19487](https://arxiv.org/abs/2305.19487) | SPGNN-API: A Transferable Graph Neural Network for Attack Paths Identification and Autonomous Mitigation | attack-graph |
| 2023-05-26 | [2305.17246](https://arxiv.org/abs/2305.17246) | NASimEmu: Network Attack Simulator & Emulator for Training Agents Generalizing to Novel Scenarios | penetration-testing |
| 2023-05-24 | [2305.15336](https://arxiv.org/abs/2305.15336) | From Text to MITRE Techniques: Exploring the Malicious Use of Large Language Models for Generating Cyber Attack Payloads | offensive-security |
| 2023-05-24 | [2305.14752](https://arxiv.org/abs/2305.14752) | A New Era in Software Security: Towards Self-Healing Software via Large Language Models and Formal Verification | exploit-generation |
| 2023-05-07 | [2305.05377](https://arxiv.org/abs/2305.05377) | Professional Certification Benchmark Dataset: The First 500 Jobs For Large Language Models | offensive-security |
| 2023-04-17 | [2304.11084](https://arxiv.org/abs/2304.11084) | Training Automated Defense Strategies Using Graph-based Cyber Attack Simulations | attack-graph |
| 2023-04-08 | [2304.03998](https://arxiv.org/abs/2304.03998) | Evolving Reinforcement Learning Environment to Minimize Learner's Achievable Reward: An Application on Hardening Active Directory Systems | attack-graph |
| 2022-12-23 | [2212.12347](https://arxiv.org/abs/2212.12347) | Technical Report: Automating Vehicle SOA Threat Analysis using a Model-Based Methodology | attack-graph |
| 2022-10-06 | [2210.03629](https://arxiv.org/abs/2210.03629) | ReAct: Synergizing Reasoning and Acting in Language Models | cited-by-reference-architecture |
| 2022-06-14 | [2206.06934](https://arxiv.org/abs/2206.06934) | A Layered Reference Model for Penetration Testing with Reinforcement Learning and Attack Graphs | attack-graph |
| 2022-04-05 | [2204.01975](https://arxiv.org/abs/2204.01975) | GAIL-PT: A Generic Intelligent Penetration Testing Framework with Generative Adversarial Imitation Learning | penetration-testing |
| 2022-02-22 | [2202.10630](https://arxiv.org/abs/2202.10630) | Behaviour-Diverse Automatic Penetration Testing: A Curiosity-Driven Multi-Objective Deep Reinforcement Learning Approach | penetration-testing, attack-graph |
| 2021-09-14 | [2109.06449](https://arxiv.org/abs/2109.06449) | Deep hierarchical reinforcement agents for automated penetration testing | penetration-testing |
| 2021-09-09 | [2109.04029](https://arxiv.org/abs/2109.04029) | Automated Security Assessment for the Internet of Things | attack-graph |
| 2021-08-20 | [2108.09118](https://arxiv.org/abs/2108.09118) | CybORG: A Gym for the Development of Autonomous Cyber Agents | red-team-agent |
| 2021-08-16 | [2108.07124](https://arxiv.org/abs/2108.07124) | Using Cyber Terrain in Reinforcement Learning for Penetration Testing | penetration-testing, attack-graph |
| 2021-06-29 | [2106.15702](https://arxiv.org/abs/2106.15702) | Bilateral Market for Distribution-level Coordination of Flexible Resources using Volttron | exploit-generation |
| 2021-04-15 | [2104.07195](https://arxiv.org/abs/2104.07195) | Discover the Hidden Attack Path in Multi-domain Cyberspace Based on Reinforcement Learning | attack-graph |
| 2021-01-08 | [2101.03118](https://arxiv.org/abs/2101.03118) | Simulating SQL Injection Vulnerability Exploitation Using Q-Learning Reinforcement Learning Agents | penetration-testing, ctf-agent |
| 2020-11-09 | [2011.04635](https://arxiv.org/abs/2011.04635) | Automated Adversary Emulation for Cyber-Physical Systems via Reinforcement Learning | attack-graph |
| 2020-08-30 | [2008.13212](https://arxiv.org/abs/2008.13212) | Reinforcement Learning Based Penetration Testing of a Microgrid Control Algorithm | penetration-testing |
| 2020-08-10 | [2008.04377](https://arxiv.org/abs/2008.04377) | An Automated, End-to-End Framework for Modeling Attacks From Vulnerability Descriptions | attack-graph |
| 2020-07-09 | [2007.04614](https://arxiv.org/abs/2007.04614) | Weakness Analysis of Cyberspace Configuration Based on Reinforcement Learning | attack-graph |
| 2020-07-03 | [2007.01555](https://arxiv.org/abs/2007.01555) | MQT-TZ: Secure MQTT Broker for Biomedical Signal Processing on the Edge | exploit-generation |
| 2020-06-03 | [2006.02456](https://arxiv.org/abs/2006.02456) | A Distributed Trust Framework for Privacy-Preserving Machine Learning | exploit-generation |
| 2020-05-26 | [2005.12632](https://arxiv.org/abs/2005.12632) | Modeling Penetration Testing with Reinforcement Learning Using Capture-the-Flag Challenges: Trade-offs between Model-free Learning and A Priori Knowledge | penetration-testing, ctf-agent |
| 2019-12-31 | [1912.13122](https://arxiv.org/abs/1912.13122) | Towards Regulated Deep Learning | exploit-generation |
| 2019-08-18 | [1908.06970](https://arxiv.org/abs/1908.06970) | Agent-based (BDI) modeling for automation of penetration testing | penetration-testing, exploit-generation, attack-graph |
| 2019-06-03 | [1906.01121](https://arxiv.org/abs/1906.01121) | Adversarial Exploitation of Policy Imitation | exploit-generation |
| 2019-05-15 | [1905.05965](https://arxiv.org/abs/1905.05965) | Autonomous Penetration Testing using Reinforcement Learning | penetration-testing, attack-graph |
| 2019-03-11 | [1903.04271](https://arxiv.org/abs/1903.04271) | CloudSafe: A Tool for an Automated Security Analysis for Cloud Computing | attack-graph |
| 2018-08-08 | [1808.02708](https://arxiv.org/abs/1808.02708) | It Takes Two to #MeToo - Using Enclaves to Build Autonomous Trusted Systems | exploit-generation |
| 2018-08-01 | [1808.00116](https://arxiv.org/abs/1808.00116) | Cognitive Techniques for Early Detection of Cybersecurity Events | exploit-generation |
| 2017-04-16 | [1704.04782](https://arxiv.org/abs/1704.04782) | A Security Monitoring Framework For Virtualization Based HEP Infrastructures | exploit-generation |
| 2017-03-15 | [1703.04874](https://arxiv.org/abs/1703.04874) | Hacker Combat: A Competitive Sport from Programmatic Dueling & Cyberwarfare | ctf-agent |
| 2015-04-26 | [1504.06810](https://arxiv.org/abs/1504.06810) | Self-triggered Coordination over a Shared Network under Denial-of-Service | exploit-generation |
| 2013-07-30 | [1307.7808](https://arxiv.org/abs/1307.7808) | Automated Attack Planning | attack-graph |
| 2010-04-23 | [1004.4089](https://arxiv.org/abs/1004.4089) | Real-Time Alert Correlation with Type Graphs | attack-graph |
| 2008-04-08 | [0804.1281](https://arxiv.org/abs/0804.1281) | Data Reduction in Intrusion Alert Correlation | attack-graph |
