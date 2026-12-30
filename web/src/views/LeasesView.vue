<template>
  <div class="page-container animate-fade-in">
    <PageHeader title="租赁合同" description="公司与出租方签订的整租房源合同：区域、项目、租期、月租金、押金与中介费">
      <template #actions>
        <button v-if="canEdit" class="btn-brand" @click="openLeaseForm()">新建合同</button>
      </template>
    </PageHeader>

    <!-- 按项目行级权限（2026-12-30）：受限成员提示当前可见的项目范围 -->
    <div
      v-if="ledgerStore.projectRestricted"
      class="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground bg-muted/60 rounded-xl px-3 py-2 mb-2"
    >
      <span>当前账号仅可查看与操作项目：</span>
      <span class="font-medium text-foreground">{{ ledgerStore.currentProjects.join('、') }}</span>
      <span class="text-[11px]">（如需调整请联系台账管理者）</span>
    </div>

        <!-- 概览卡片 -->
    <div class="grid grid-cols-2 lg:grid-cols-4 gap-3 mb-3">
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">合同总数</div>
        <div class="text-2xl font-semibold tabular-nums mt-1">{{ summary.leases }}</div>
      </div>
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">已过期</div>
        <div class="text-2xl font-semibold tabular-nums mt-1 text-rose-500">{{ summary.lease_overdue }}</div>
      </div>
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">60 天内到期</div>
        <div class="text-2xl font-semibold tabular-nums mt-1 text-amber-500">{{ summary.lease_expiring }}</div>
      </div>
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">在租月租金合计</div>
        <div class="text-2xl font-semibold tabular-nums mt-1">{{ money(summary.monthly_rent) }}<span class="text-xs text-muted-foreground ml-1">元</span></div>
      </div>
    </div>
    <div class="grid grid-cols-2 lg:grid-cols-4 gap-3 mb-4">
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">房源数</div>
        <div class="text-2xl font-semibold tabular-nums mt-1">{{ summary.rooms }}</div>
      </div>
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">床位（已住/总数）</div>
        <div class="text-2xl font-semibold tabular-nums mt-1">{{ summary.occupied_beds }}<span class="text-sm text-muted-foreground">/{{ summary.beds }}</span></div>
        <div class="text-[11px] text-muted-foreground mt-0.5">空置 {{ summary.vacant_beds }} 张</div>
      </div>
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">在住人数</div>
        <div class="text-2xl font-semibold tabular-nums mt-1">{{ summary.residents }}</div>
        <div class="text-[11px] text-muted-foreground mt-0.5">入住率 {{ summary.occupancy_rate.toFixed(1) }}%</div>
      </div>
      <div class="surface rounded-2xl px-4 py-3">
        <div class="text-xs text-muted-foreground">人均住宿成本</div>
        <div class="text-2xl font-semibold tabular-nums mt-1">{{ money(summary.per_capita) }}<span class="text-xs text-muted-foreground ml-1">元/人月</span></div>
        <div class="text-[11px] text-muted-foreground mt-0.5">公司月成本 {{ money(summary.company_cost_monthly) }} 元</div>
      </div>
    </div>

    <!-- 按分公司 / 区域 / 项目拆分（2026-12-30） -->
    <div class="surface rounded-2xl p-4 mb-4">
      <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
        <div>
          <h3 class="text-sm font-semibold text-foreground">按维度拆分</h3>
          <p class="text-[11px] text-muted-foreground mt-0.5">按分公司 / 区域 / 项目分别统计床位、在住人数与人均住宿成本</p>
        </div>
        <div class="flex items-center gap-1.5">
          <button
            v-for="d in breakdownDims"
            :key="d.key"
            type="button"
            class="px-2.5 py-1 rounded-lg text-xs font-medium transition-colors"
            :class="breakdownDim === d.key ? 'bg-brand-500 text-white' : 'text-muted-foreground hover:bg-muted'"
            @click="setBreakdownDim(d.key)"
          >{{ d.label }}</button>
        </div>
      </div>
      <div v-if="!summary.groups || !summary.groups.length" class="text-sm text-muted-foreground py-4 text-center">暂无数据</div>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-sm">
          <thead>
            <tr class="border-b border-border text-left text-xs text-muted-foreground">
              <th class="py-2 px-2 font-medium whitespace-nowrap">{{ breakdownDimLabel }}</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">房间</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">床位（已住/总）</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">在住人数</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">月租金</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">公司月成本</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">人均成本</th>
              <th class="py-2 px-2 font-medium text-right whitespace-nowrap">入住率</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="g in summary.groups" :key="g.key" class="border-b border-border/60">
              <td class="py-2 px-2 font-medium whitespace-nowrap">{{ g.key }}</td>
              <td class="py-2 px-2 text-right tabular-nums">{{ g.rooms }}</td>
              <td class="py-2 px-2 text-right tabular-nums">{{ g.occupied_beds }}/{{ g.beds }}</td>
              <td class="py-2 px-2 text-right tabular-nums">{{ g.residents }}</td>
              <td class="py-2 px-2 text-right tabular-nums">{{ money(g.monthly_rent) }}</td>
              <td class="py-2 px-2 text-right tabular-nums">{{ money(g.company_cost_monthly) }}</td>
              <td class="py-2 px-2 text-right tabular-nums font-semibold">{{ money(g.per_capita) }}</td>
              <td class="py-2 px-2 text-right tabular-nums">{{ g.occupancy_rate.toFixed(1) }}%</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 合同 / 床位 / 费用项 三个页签 -->
    <div class="flex items-center gap-2 mb-3">
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        class="px-3 py-1.5 rounded-lg text-sm font-medium transition-colors"
        :class="activeTab === tab.key ? 'bg-brand-500 text-white' : 'text-muted-foreground hover:bg-muted'"
        @click="activeTab = tab.key"
      >{{ tab.label }}</button>
    </div>

    <template v-if="activeTab === 'leases'">
      <FilterPanel :summary="filterSummary" :active-count="activeCount">
        <div class="flex flex-wrap items-center gap-3">
          <input v-model="keyword" type="search" class="input-field !py-2 !w-[220px]" placeholder="合同编号 / 分公司 / 区域 / 项目 / 地址" @keyup.enter="loadLeases" />
          <input v-model="branch" type="text" class="input-field !py-2 !w-[140px]" placeholder="分公司" @keyup.enter="loadLeases" />
          <input v-model="region" type="text" class="input-field !py-2 !w-[160px]" placeholder="区域" @keyup.enter="loadLeases" />
          <input v-model="project" type="text" class="input-field !py-2 !w-[160px]" placeholder="项目" @keyup.enter="loadLeases" />
          <button class="btn-brand !py-2" @click="loadLeases">查询</button>
          <button type="button" class="btn-ghost !py-2" @click="resetFilters">重置</button>
        </div>
      </FilterPanel>

      <div class="surface rounded-2xl overflow-hidden">
        <div class="overflow-x-auto">
          <table class="w-full text-sm">
            <thead>
              <tr class="border-b border-border text-left text-xs text-muted-foreground">
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">合同编号</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">分公司</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">区域 / 项目</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">地址</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">租期</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap text-right">月租金</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap text-right">押金</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap text-right">中介费</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">已签合同</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap text-center">房间</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">到期</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="loading"><td colspan="11" class="py-8 text-center text-muted-foreground">加载中…</td></tr>
              <tr v-else-if="!leases.length"><td colspan="11" class="py-8 text-center text-muted-foreground">还没有合同，点右上角「新建合同」开始登记</td></tr>
              <tr v-for="l in leases" :key="l.id" class="border-b border-border/60">
                <td class="py-2.5 px-3 font-medium whitespace-nowrap">{{ l.lease_no }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">{{ l.branch || '—' }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <span>{{ l.region || '—' }}</span>
                  <span v-if="l.project" class="text-muted-foreground"> / {{ l.project }}</span>
                </td>
                <td class="py-2.5 px-3 max-w-[220px] truncate" :title="l.address">{{ l.address || '—' }}</td>
                <td class="py-2.5 px-3 text-xs whitespace-nowrap tabular-nums">{{ l.start_date || '—' }} ~ {{ l.end_date || '—' }}</td>
                <td class="py-2.5 px-3 text-right tabular-nums whitespace-nowrap">{{ money(l.monthly_rent) }}</td>
                <td class="py-2.5 px-3 text-right tabular-nums text-muted-foreground whitespace-nowrap">{{ money(l.deposit) }}</td>
                <td class="py-2.5 px-3 text-right tabular-nums text-muted-foreground whitespace-nowrap">
                  {{ money(l.agency_fee) }}<span v-if="l.agency_fee_cycle" class="text-[10px]">/{{ l.agency_fee_cycle }}</span>
                </td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <span :class="l.signed ? 'text-emerald-600 dark:text-emerald-400' : 'text-amber-600 dark:text-amber-400'">{{ l.signed ? '已签' : '未签' }}</span>
                </td>
                <td class="py-2.5 px-3 text-center tabular-nums">{{ l.room_count }}</td>
                <td class="py-2.5 px-3 text-xs whitespace-nowrap">
                  <span v-if="!l.end_date" class="text-muted-foreground">—</span>
                  <span v-else-if="l.overdue" class="text-rose-500">已过期 {{ Math.abs(l.days_to_end) }} 天</span>
                  <span v-else-if="l.expiring_soon" class="text-amber-500">{{ l.days_to_end }} 天后到期</span>
                  <span v-else class="tabular-nums">{{ l.end_date }}</span>
                </td>                <td class="py-2.5 px-3 whitespace-nowrap">
                  <button v-if="canEdit" class="text-brand-600 hover:underline dark:text-brand-300 mr-3" @click="openLeaseForm(l)">编辑</button>
                  <button v-if="canFull" class="text-rose-500 hover:underline" @click="askDeleteLease(l)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="total > pageSize" class="px-4 py-3 border-t border-border">
          <Pagination :page="page" :page-size="pageSize" :total="total" @change="onPageChange" />
        </div>
      </div>
    </template>

    <template v-else-if="activeTab === 'beds'">
      <FilterPanel summary="按房间登记床位（上下铺、床位号），空置床位与入住率自动统计" :active-count="bedRoomId ? 1 : 0">
        <div class="flex flex-wrap items-center gap-3">
          <select v-model.number="bedRoomId" class="input-field !py-2 !w-[240px]" @change="loadBeds">
            <option :value="0">全部房间</option>
            <option v-for="r in rooms" :key="r.id" :value="r.id">{{ r.room_no }}</option>
          </select>
          <button class="btn-brand !py-2" @click="loadBeds">查询</button>
          <button v-if="canEdit && bedRoomId" class="btn-brand !py-2" @click="openBedForm()">新增床位</button>
        </div>
      </FilterPanel>

      <div class="surface rounded-2xl overflow-hidden">
        <div class="overflow-x-auto">
          <table class="w-full text-sm">
            <thead>
              <tr class="border-b border-border text-left text-xs text-muted-foreground">
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">房间</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">床位号</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">上下铺</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">状态</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">占用情况</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">备注</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="bedLoading"><td colspan="7" class="py-8 text-center text-muted-foreground">加载中…</td></tr>
              <tr v-else-if="!beds.length"><td colspan="7" class="py-8 text-center text-muted-foreground">暂无床位，先在「房源管理」里选一个房间登记床位</td></tr>
              <tr v-for="b in beds" :key="b.id" class="border-b border-border/60">
                <td class="py-2.5 px-3 whitespace-nowrap">{{ roomLabel(b.room_id) }}</td>
                <td class="py-2.5 px-3 font-medium whitespace-nowrap">{{ b.bed_no }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">{{ b.bunk || '—' }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <span :class="bedStatusClass(b.status)">{{ b.status || '可用' }}</span>
                </td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <span v-if="b.occupied" class="text-emerald-600 dark:text-emerald-400">{{ b.occupant_name || '已占用' }}</span>
                  <span v-else class="text-muted-foreground">空置</span>
                </td>
                <td class="py-2.5 px-3 max-w-[200px] truncate" :title="b.notes">{{ b.notes || '—' }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <button v-if="canEdit" class="text-brand-600 hover:underline dark:text-brand-300 mr-3" @click="openBedForm(b)">编辑</button>
                  <button v-if="canFull" class="text-rose-500 hover:underline" @click="askDeleteBed(b)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>

    <template v-else>
      <FilterPanel summary="按房间登记水电、采暖、物业等费用，并标明由谁承担" :active-count="costFilterCount">
        <div class="flex flex-wrap items-center gap-3">
          <select v-model.number="costRoomId" class="input-field !py-2 !w-[220px]" @change="loadCostItems">
            <option :value="0">全部房间</option>
            <option v-for="r in rooms" :key="r.id" :value="r.id">{{ r.room_no }}</option>
          </select>
          <select v-model="costTypeFilter" class="input-field !py-2 !w-[160px]" @change="loadCostItems">
            <option value="">全部类型</option>
            <option v-for="t in DORM_COST_TYPES" :key="t" :value="t">{{ t }}</option>
          </select>
          <select v-model="costBearerFilter" class="input-field !py-2 !w-[140px]" @change="loadCostItems">
            <option value="">全部承担方</option>
            <option v-for="b in DORM_BEARERS" :key="b" :value="b">{{ b }}</option>
          </select>
          <button v-if="canEdit" class="btn-brand !py-2" @click="openCostForm()">新增费用项</button>
        </div>
      </FilterPanel>

      <div class="surface rounded-2xl overflow-hidden">
        <div class="overflow-x-auto">
          <table class="w-full text-sm">
            <thead>
              <tr class="border-b border-border text-left text-xs text-muted-foreground">
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">房间</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">费用类型</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap text-right">金额</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">周期</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">承担方</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">计入人均成本</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">备注</th>
                <th class="py-2.5 px-3 font-medium whitespace-nowrap">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="costLoading"><td colspan="8" class="py-8 text-center text-muted-foreground">加载中…</td></tr>
              <tr v-else-if="!costItems.length"><td colspan="8" class="py-8 text-center text-muted-foreground">暂无费用项</td></tr>
              <tr v-for="it in costItems" :key="it.id" class="border-b border-border/60">
                <td class="py-2.5 px-3 whitespace-nowrap">{{ roomLabel(it.room_id) }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">{{ it.cost_type }}</td>
                <td class="py-2.5 px-3 text-right tabular-nums whitespace-nowrap">{{ money(it.amount) }}<span v-if="it.unit" class="text-[10px] text-muted-foreground">/{{ it.unit }}</span></td>
                <td class="py-2.5 px-3 whitespace-nowrap">{{ it.cycle }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <span :class="bearerClass(it.bearer)">{{ it.bearer }}</span>
                </td>
                <td class="py-2.5 px-3 whitespace-nowrap">{{ it.include_in_per_capita ? '是' : '否' }}</td>
                <td class="py-2.5 px-3 max-w-[200px] truncate" :title="it.notes">{{ it.notes || '—' }}</td>
                <td class="py-2.5 px-3 whitespace-nowrap">
                  <button v-if="canEdit" class="text-brand-600 hover:underline dark:text-brand-300 mr-3" @click="openCostForm(it)">编辑</button>
                  <button v-if="canFull" class="text-rose-500 hover:underline" @click="askDeleteCost(it)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>

    <!-- 合同表单 -->
    <Modal v-model="showLeaseForm" :title="leaseForm.id ? '编辑合同' : '新建合同'">
      <form class="space-y-3" @submit.prevent="saveLease">
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">合同编号 *</label>
            <input v-model="leaseForm.lease_no" type="text" class="input-field" placeholder="如 L-2026-001" />
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">分公司</label>
            <input v-model="leaseForm.branch" type="text" class="input-field" placeholder="如 食品分公司" />
          </div>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">区域</label>
            <input v-model="leaseForm.region" type="text" class="input-field" placeholder="如 华北一区" />
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">项目名称</label>
            <input v-model="leaseForm.project" type="text" class="input-field" placeholder="如 北京联通大厦" />
          </div>
        </div>
        <div>
          <label class="text-xs font-semibold text-muted-foreground block mb-1.5">出租方</label>
          <input v-model="leaseForm.landlord" type="text" class="input-field" placeholder="选填" />
        </div>
        <div>
          <label class="text-xs font-semibold text-muted-foreground block mb-1.5">合同地址</label>
          <input v-model="leaseForm.address" type="text" class="input-field" placeholder="选填" />
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">起租期</label>
            <DateField v-model="leaseForm.start_date" type="date" placeholder="选填" />
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">到期日</label>
            <DateField v-model="leaseForm.end_date" type="date" placeholder="选填" />
          </div>
        </div>
        <div class="grid grid-cols-3 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">月租金（元）</label>
            <input v-model.number="leaseForm.monthly_rent" type="number" step="0.01" min="0" class="input-field" />
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">押金（元）</label>
            <input v-model.number="leaseForm.deposit" type="number" step="0.01" min="0" class="input-field" />
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">中介费（元）</label>
            <input v-model.number="leaseForm.agency_fee" type="number" step="0.01" min="0" class="input-field" />
          </div>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">中介费周期</label>
            <select v-model="leaseForm.agency_fee_cycle" class="input-field">
              <option v-for="c in DORM_CYCLES" :key="c" :value="c">{{ c }}</option>
            </select>
          </div>
          <div class="flex items-end">
            <label class="flex items-center gap-2 text-sm text-foreground pb-2">
              <input v-model="leaseForm.signed" type="checkbox" class="h-4 w-4 rounded border-border" />
              已签订租赁合同
            </label>
          </div>
        </div>
        <div>
          <label class="text-xs font-semibold text-muted-foreground block mb-1.5">备注</label>
          <textarea v-model="leaseForm.notes" rows="2" class="input-field" placeholder="选填"></textarea>
        </div>
        <p v-if="leaseError" class="text-xs text-rose-500">{{ leaseError }}</p>
        <div class="flex justify-end gap-2 pt-1">
          <button type="button" class="btn-ghost" @click="showLeaseForm = false">取消</button>
          <button type="submit" class="btn-brand" :disabled="saving">{{ saving ? '保存中…' : '保存' }}</button>
        </div>
      </form>
    </Modal>

    <!-- 费用项表单 -->
    <Modal v-model="showCostForm" :title="costForm.id ? '编辑费用项' : '新增费用项'">
      <form class="space-y-3" @submit.prevent="saveCost">
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">房间 *</label>
            <select v-model.number="costForm.room_id" class="input-field">
              <option :value="0">请选择房间</option>
              <option v-for="r in rooms" :key="r.id" :value="r.id">{{ r.room_no }}</option>
            </select>
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">费用类型</label>
            <select v-model="costForm.cost_type" class="input-field">
              <option v-for="t in DORM_COST_TYPES" :key="t" :value="t">{{ t }}</option>
            </select>
          </div>
        </div>
        <div class="grid grid-cols-3 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">金额（元）</label>
            <input v-model.number="costForm.amount" type="number" step="0.01" min="0" class="input-field" />
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">周期</label>
            <select v-model="costForm.cycle" class="input-field">
              <option v-for="c in DORM_CYCLES" :key="c" :value="c">{{ c }}</option>
            </select>
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">承担方</label>
            <select v-model="costForm.bearer" class="input-field">
              <option v-for="b in DORM_BEARERS" :key="b" :value="b">{{ b }}</option>
            </select>
          </div>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">单价说明（选填）</label>
            <input v-model="costForm.unit" type="text" class="input-field" placeholder="如 元/吨、元/度" />
          </div>
          <div class="flex items-end">
            <label class="flex items-center gap-2 text-sm text-foreground pb-2">
              <input v-model="costForm.include_in_per_capita" type="checkbox" class="h-4 w-4 rounded border-border" />
              计入人均成本
            </label>
          </div>
        </div>
        <div>
          <label class="text-xs font-semibold text-muted-foreground block mb-1.5">备注</label>
          <input v-model="costForm.notes" type="text" class="input-field" placeholder="选填" />
        </div>
        <p v-if="costError" class="text-xs text-rose-500">{{ costError }}</p>
        <div class="flex justify-end gap-2 pt-1">
          <button type="button" class="btn-ghost" @click="showCostForm = false">取消</button>
          <button type="submit" class="btn-brand" :disabled="saving">{{ saving ? '保存中…' : '保存' }}</button>
        </div>
      </form>
    </Modal>

    <!-- 床位表单 -->
    <Modal v-model="showBedForm" :title="bedForm.id ? '编辑床位' : '新增床位'">
      <form class="space-y-3" @submit.prevent="saveBed">
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">房间 *</label>
            <select v-model.number="bedForm.room_id" class="input-field" :disabled="!!bedForm.id">
              <option :value="0">请选择房间</option>
              <option v-for="r in rooms" :key="r.id" :value="r.id">{{ r.room_no }}</option>
            </select>
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">床位号 *</label>
            <input v-model="bedForm.bed_no" type="text" class="input-field" placeholder="如 1号床 / A" />
          </div>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">上下铺</label>
            <select v-model="bedForm.bunk" class="input-field">
              <option value="">单层床</option>
              <option value="上铺">上铺</option>
              <option value="下铺">下铺</option>
            </select>
          </div>
          <div>
            <label class="text-xs font-semibold text-muted-foreground block mb-1.5">状态</label>
            <select v-model="bedForm.status" class="input-field">
              <option value="可用">可用</option>
              <option value="维修">维修</option>
              <option value="停用">停用</option>
            </select>
          </div>
        </div>
        <div>
          <label class="text-xs font-semibold text-muted-foreground block mb-1.5">备注</label>
          <input v-model="bedForm.notes" type="text" class="input-field" placeholder="选填" />
        </div>
        <p v-if="bedError" class="text-xs text-rose-500">{{ bedError }}</p>
        <div class="flex justify-end gap-2 pt-1">
          <button type="button" class="btn-ghost" @click="showBedForm = false">取消</button>
          <button type="submit" class="btn-brand" :disabled="saving">{{ saving ? '保存中…' : '保存' }}</button>
        </div>
      </form>
    </Modal>

    <ConfirmDialog v-model="confirmState.show" title="删除" :message="confirmState.message" confirm-type="danger" @confirm="confirmState.action?.()" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import PageHeader from '../components/PageHeader.vue'
import FilterPanel from '../components/FilterPanel.vue'
import Modal from '../components/Modal.vue'
import DateField from '../components/DateField.vue'
import Pagination from '../components/Pagination.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import { useLedgerStore } from '../stores/ledger'
import { toast } from '../utils/toast'
import { getRooms, type Room } from '../api/rental'
import {
  createLease, updateLease, deleteLease, getLeases,
  createCostItem, updateCostItem, deleteCostItem, getCostItems, getDormSummary,
  createBed, updateBed, deleteBed, getBeds,
  DORM_BEARERS, DORM_COST_TYPES, DORM_CYCLES,
  type BedRow, type CostItem, type DormSummary, type LeaseRow,
} from '../api/dorm'

const ledgerStore = useLedgerStore()
const canEdit = computed(() => ledgerStore.canEdit('rooms'))
const canFull = computed(() => ledgerStore.canFull('rooms'))

type LeaseTabKey = 'leases' | 'beds' | 'costs'

const tabs: { key: LeaseTabKey; label: string }[] = [
  { key: 'leases', label: '租赁合同' },
  { key: 'beds', label: '床位' },
  { key: 'costs', label: '费用项' },
]
const activeTab = ref<LeaseTabKey>('leases')

function money(v: number) { return Number(v || 0).toFixed(2) }
function bearerClass(bearer: string) {
  if (bearer === '公司') return 'text-brand-600 dark:text-brand-300'
  if (bearer === '员工') return 'text-emerald-600 dark:text-emerald-400'
  return 'text-muted-foreground'
}

// ---------------- 合同 ----------------
const leases = ref<LeaseRow[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const loading = ref(false)
const keyword = ref('')
const branch = ref('')
const region = ref('')
const project = ref('')
// 按维度拆分（2026-12-30）：分公司 / 区域 / 项目
type BreakdownDim = 'branch' | 'region' | 'project'
const breakdownDims: { key: BreakdownDim; label: string }[] = [
  { key: 'branch', label: '按分公司' },
  { key: 'region', label: '按区域' },
  { key: 'project', label: '按项目' },
]
const breakdownDim = ref<BreakdownDim>('region')
const breakdownDimLabel = computed(() => ({ branch: '分公司', region: '区域', project: '项目' }[breakdownDim.value]))
const summary = reactive<DormSummary>({
  rooms: 0, beds: 0, occupied_beds: 0, vacant_beds: 0, residents: 0,
  tenants_active: 0, members_active: 0, leases: 0, lease_overdue: 0,
  lease_expiring: 0, monthly_rent: 0, company_cost_monthly: 0, per_capita: 0,
  occupancy_rate: 0,
})

const activeCount = computed(() => (keyword.value ? 1 : 0) + (branch.value ? 1 : 0) + (region.value ? 1 : 0) + (project.value ? 1 : 0))
const filterSummary = computed(() => `共 ${total.value} 份合同`)

async function loadLeases() {
  loading.value = true
  try {
    const res = await getLeases({
      page: page.value, pageSize: pageSize.value,
      keyword: keyword.value || undefined,
      branch: branch.value || undefined,
      region: region.value || undefined,
      project: project.value || undefined,
    })
    const data = res.data?.data
    leases.value = (data?.items || []) as LeaseRow[]
    total.value = Number(data?.total || 0)
  } catch {
    toast('加载合同失败', 'error')
  } finally {
    loading.value = false
  }
}

async function loadSummary() {
  try {
    const res = await getDormSummary(breakdownDim.value)
    if (res.data?.code === 0 && res.data.data) Object.assign(summary, res.data.data)
  } catch { /* 汇总失败不影响列表 */ }
}

function setBreakdownDim(dim: BreakdownDim) {
  if (breakdownDim.value === dim) return
  breakdownDim.value = dim
  void loadSummary()
}

function resetFilters() {
  keyword.value = ''
  branch.value = ''
  region.value = ''
  project.value = ''
  page.value = 1
  loadLeases()
}

function onPageChange(p: number) {
  page.value = p
  loadLeases()
}

const showLeaseForm = ref(false)
const saving = ref(false)
const leaseError = ref('')
const leaseForm = reactive({
  id: 0, lease_no: '', branch: '', region: '', project: '', address: '',
  start_date: '', end_date: '', monthly_rent: 0, deposit: 0,
  agency_fee: 0, agency_fee_cycle: '一次性', signed: false, landlord: '', notes: '',
})

function openLeaseForm(l?: LeaseRow) {
  leaseError.value = ''
  if (l) {
    Object.assign(leaseForm, {
      id: l.id, lease_no: l.lease_no, branch: l.branch || '', region: l.region, project: l.project, address: l.address,
      start_date: l.start_date || '', end_date: l.end_date || '', monthly_rent: l.monthly_rent,
      deposit: l.deposit, agency_fee: l.agency_fee, agency_fee_cycle: l.agency_fee_cycle || '一次性',
      signed: l.signed, landlord: l.landlord || '', notes: l.notes || '',
    })
  } else {
    Object.assign(leaseForm, {
      id: 0, lease_no: '', branch: '', region: '', project: '', address: '',
      start_date: '', end_date: '', monthly_rent: 0, deposit: 0,
      agency_fee: 0, agency_fee_cycle: '一次性', signed: false, landlord: '', notes: '',
    })
  }
  showLeaseForm.value = true
}

async function saveLease() {
  leaseError.value = ''
  if (!leaseForm.lease_no.trim()) { leaseError.value = '合同编号不能为空'; return }
  saving.value = true
  try {
    const payload = { ...leaseForm }
    if (leaseForm.id) await updateLease(leaseForm.id, payload)
    else await createLease(payload)
    toast('已保存合同')
    showLeaseForm.value = false
    await loadLeases()
    await loadSummary()
  } catch (err: any) {
    leaseError.value = err?.response?.data?.message || '保存失败'
  } finally {
    saving.value = false
  }
}

const confirmState = reactive<{ show: boolean; message: string; action?: () => void }>({ show: false, message: '' })
function askDeleteLease(l: LeaseRow) {
  confirmState.message = `确定删除合同「${l.lease_no}」吗？`
  confirmState.action = async () => {
    try {
      await deleteLease(l.id)
      toast('已删除')
      await loadLeases()
      await loadSummary()
    } catch (err: any) {
      toast(err?.response?.data?.message || '删除失败', 'error')
    }
  }
  confirmState.show = true
}

// ---------------- 床位 ----------------
const beds = ref<BedRow[]>([])
const bedLoading = ref(false)
const bedRoomId = ref(0)
const showBedForm = ref(false)
const bedError = ref('')
const bedForm = reactive({
  id: 0, room_id: 0, bed_no: '', bunk: '', status: '可用', notes: '',
})

function bedStatusClass(status: string) {
  if (status === '维修') return 'text-amber-600 dark:text-amber-400'
  if (status === '停用') return 'text-muted-foreground'
  return 'text-emerald-600 dark:text-emerald-400'
}

async function loadBeds() {
  bedLoading.value = true
  try {
    const res = await getBeds({ room_id: bedRoomId.value || undefined })
    beds.value = (res.data?.code === 0 ? (res.data.data || []) : []) as BedRow[]
  } catch {
    toast('加载床位失败', 'error')
  } finally {
    bedLoading.value = false
  }
}

function openBedForm(b?: BedRow) {
  bedError.value = ''
  if (b) {
    Object.assign(bedForm, {
      id: b.id, room_id: b.room_id, bed_no: b.bed_no, bunk: b.bunk || '',
      status: b.status || '可用', notes: b.notes || '',
    })
  } else {
    Object.assign(bedForm, {
      id: 0, room_id: bedRoomId.value || 0, bed_no: '', bunk: '',
      status: '可用', notes: '',
    })
  }
  showBedForm.value = true
}

async function saveBed() {
  bedError.value = ''
  if (!bedForm.room_id) { bedError.value = '请选择房间'; return }
  if (!bedForm.bed_no.trim()) { bedError.value = '床位号不能为空'; return }
  saving.value = true
  try {
    const payload = {
      bed_no: bedForm.bed_no.trim(),
      bunk: bedForm.bunk,
      status: bedForm.status,
      notes: bedForm.notes,
    }
    if (bedForm.id) await updateBed(bedForm.id, payload)
    else await createBed(bedForm.room_id, payload)
    toast('已保存床位')
    showBedForm.value = false
    await loadBeds()
    await loadSummary()
  } catch (err: any) {
    bedError.value = err?.response?.data?.message || '保存失败'
  } finally {
    saving.value = false
  }
}

function askDeleteBed(b: BedRow) {
  confirmState.message = `确定删除床位「${b.bed_no}」吗？`
  confirmState.action = async () => {
    try {
      await deleteBed(b.id)
      toast('已删除')
      await loadBeds()
      await loadSummary()
    } catch (err: any) {
      toast(err?.response?.data?.message || '删除失败', 'error')
    }
  }
  confirmState.show = true
}

// ---------------- 费用项 ----------------
const costItems = ref<CostItem[]>([])
const costLoading = ref(false)
const costRoomId = ref(0)
const costTypeFilter = ref('')
const costBearerFilter = ref('')
const rooms = ref<Room[]>([])
const costFilterCount = computed(() => (costRoomId.value ? 1 : 0) + (costTypeFilter.value ? 1 : 0) + (costBearerFilter.value ? 1 : 0))

function roomLabel(roomId: number) {
  const r = rooms.value.find((x) => x.id === roomId)
  return r ? r.room_no : (roomId ? `#${roomId}` : '—')
}

async function loadRooms() {
  try {
    const res = await getRooms({ page: 1, pageSize: 200 })
    const data = res.data?.data
    rooms.value = (data?.items || []) as Room[]
  } catch { rooms.value = [] }
}

async function loadCostItems() {
  costLoading.value = true
  try {
    const res = await getCostItems({
      room_id: costRoomId.value || undefined,
      cost_type: costTypeFilter.value || undefined,
      bearer: costBearerFilter.value || undefined,
    })
    costItems.value = (res.data?.code === 0 ? (res.data.data || []) : []) as CostItem[]
  } catch {
    toast('加载费用项失败', 'error')
  } finally {
    costLoading.value = false
  }
}

const showCostForm = ref(false)
const costError = ref('')
const costForm = reactive({
  id: 0, room_id: 0, lease_id: 0, cost_type: '水电费', amount: 0,
  cycle: '月', bearer: '公司', include_in_per_capita: true, unit: '', notes: '',
})

function openCostForm(it?: CostItem) {
  costError.value = ''
  if (it) {
    Object.assign(costForm, {
      id: it.id, room_id: it.room_id, lease_id: it.lease_id || 0, cost_type: it.cost_type,
      amount: it.amount, cycle: it.cycle || '月', bearer: it.bearer || '公司',
      include_in_per_capita: it.include_in_per_capita, unit: it.unit || '', notes: it.notes || '',
    })
  } else {
    Object.assign(costForm, {
      id: 0, room_id: costRoomId.value || 0, lease_id: 0, cost_type: '水电费', amount: 0,
      cycle: '月', bearer: '公司', include_in_per_capita: true, unit: '', notes: '',
    })
  }
  showCostForm.value = true
}

async function saveCost() {
  costError.value = ''
  if (!costForm.room_id) { costError.value = '请选择房间'; return }
  saving.value = true
  try {
    const payload = { ...costForm }
    if (costForm.id) await updateCostItem(costForm.id, payload)
    else await createCostItem(payload)
    toast('已保存费用项')
    showCostForm.value = false
    await loadCostItems()
    await loadSummary()
  } catch (err: any) {
    costError.value = err?.response?.data?.message || '保存失败'
  } finally {
    saving.value = false
  }
}

function askDeleteCost(it: CostItem) {
  confirmState.message = `确定删除「${it.cost_type}」这条费用项吗？`
  confirmState.action = async () => {
    try {
      await deleteCostItem(it.id)
      toast('已删除')
      await loadCostItems()
      await loadSummary()
    } catch (err: any) {
      toast(err?.response?.data?.message || '删除失败', 'error')
    }
  }
  confirmState.show = true
}

onMounted(async () => {
  await loadLeases()
  await loadSummary()
  await loadRooms()
  await loadCostItems()
  await loadBeds()
})
</script>
